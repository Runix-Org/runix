package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runix/internal/datadb"
	"runix/internal/launchable"
)

const createAliasPreferences = datadb.AliasPreferencesTable

// AliasConflictError reports the saved alias that owns a requested canonical key.
type AliasConflictError struct {
	Identity launchable.Identity
	Alias    Alias
}

func (e *AliasConflictError) Error() string {
	return fmt.Sprintf("alias is already assigned to %s/%s", e.Identity.ProviderID, e.Identity.ItemID)
}

func validateAliasSchema(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE name='alias_preferences' AND type='table'").Scan(&definition); err != nil {
		return err
	}
	if definition != createAliasPreferences {
		return errors.New("state database has an incompatible alias_preferences table")
	}
	_, err := loadAliases(ctx, tx)
	return err
}

func loadAliases(ctx context.Context, q queryer) (aliases map[launchable.Identity]Alias, err error) {
	rows, err := q.QueryContext(ctx, `SELECT provider_id,item_id,alias_text,alias_key,
		typeof(provider_id),typeof(item_id),typeof(alias_text),typeof(alias_key) FROM alias_preferences`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	aliases = make(map[launchable.Identity]Alias)
	for rows.Next() {
		var id launchable.Identity
		var alias Alias
		var types [4]string
		if err = rows.Scan(&id.ProviderID, &id.ItemID, &alias.Text, &alias.Key,
			&types[0], &types[1], &types[2], &types[3]); err != nil {
			return nil, err
		}
		normalized, normalizeErr := NormalizeAlias(alias.Text)
		if !validIdentity(id) || types != [4]string{"text", "text", "text", "text"} ||
			normalizeErr != nil || normalized != alias {
			return nil, errors.New("aliases contain invalid identity or normalized text/key")
		}
		if _, ok := aliases[id]; ok {
			return nil, errors.New("aliases contain duplicate identities")
		}
		aliases[id] = alias
	}
	return aliases, rows.Err()
}
