package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"runix/internal/datadb"
	"runix/internal/launchable"
)

// PreferenceStore borrows the shared DATA owner. It never closes data.
type PreferenceStore struct{ data *datadb.Store }

// OpenPreferences validates and borrows preferences in DATA.
func OpenPreferences(ctx context.Context, data *datadb.Store) (*PreferenceStore, error) {
	if data == nil {
		return nil, errors.New("preferences need an open DATA store")
	}
	if err := data.Read(ctx, func(tx *sql.Tx) error {
		if err := datadb.ValidatePreferenceTables(ctx, tx); err != nil {
			return err
		}
		if _, err := loadFavorites(ctx, tx); err != nil {
			return err
		}
		if _, err := loadAliases(ctx, tx); err != nil {
			return err
		}
		return validateBrowserValues(ctx, tx)
	}); err != nil {
		return nil, fmt.Errorf("validate DATA preferences: %w", err)
	}
	return &PreferenceStore{data: data}, nil
}

func (p *PreferenceStore) LoadFavorites(ctx context.Context) ([]launchable.Identity, error) {
	var result []launchable.Identity
	err := p.data.Read(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = loadFavorites(ctx, tx)
		return err
	})
	return result, err
}

func (p *PreferenceStore) SetFavorite(
	ctx context.Context, id launchable.Identity, pinned bool,
) ([]launchable.Identity, error) {
	if !validIdentity(id) {
		return nil, errors.New("favorites need a provider and a nonempty item ID")
	}
	var result []launchable.Identity
	err := p.data.Write(ctx, func(tx *sql.Tx) error {
		if err := requireGroupCommandTarget(ctx, tx, id); err != nil {
			return err
		}
		var err error
		if pinned {
			_, err = tx.ExecContext(ctx, `INSERT INTO favorite_preferences(provider_id,item_id,position)
				SELECT ?,?,COALESCE(MAX(position),-1)+1 FROM favorite_preferences
				HAVING NOT EXISTS(SELECT 1 FROM favorite_preferences WHERE provider_id=? AND item_id=?)`,
				id.ProviderID, id.ItemID, id.ProviderID, id.ItemID)
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM favorite_preferences WHERE provider_id=? AND item_id=?",
				id.ProviderID, id.ItemID)
		}
		if err != nil {
			return fmt.Errorf("save favorite: %w", err)
		}
		result, err = loadFavorites(ctx, tx)
		return err
	})
	return result, err
}

func (p *PreferenceStore) LoadAliases(ctx context.Context) (map[launchable.Identity]Alias, error) {
	var result map[launchable.Identity]Alias
	err := p.data.Read(ctx, func(tx *sql.Tx) error { var err error; result, err = loadAliases(ctx, tx); return err })
	return result, err
}

func (p *PreferenceStore) SetAlias(
	ctx context.Context, id launchable.Identity, input string,
) (map[launchable.Identity]Alias, error) {
	if !validIdentity(id) {
		return nil, errors.New("aliases need a provider and a nonempty item ID")
	}
	alias, err := NormalizeAlias(input)
	if err != nil {
		return nil, err
	}
	var result map[launchable.Identity]Alias
	err = p.data.Write(ctx, func(tx *sql.Tx) error {
		if targetErr := requireGroupCommandTarget(ctx, tx, id); targetErr != nil {
			return targetErr
		}
		var owner launchable.Identity
		var existing Alias
		e := tx.QueryRowContext(ctx,
			"SELECT provider_id,item_id,alias_text,alias_key FROM alias_preferences WHERE alias_key=?",
			alias.Key).Scan(&owner.ProviderID, &owner.ItemID, &existing.Text, &existing.Key)
		if e == nil && owner != id {
			return &AliasConflictError{Identity: owner, Alias: existing}
		}
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if _, e = tx.ExecContext(ctx,
			`INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key) VALUES(?,?,?,?) `+
				`ON CONFLICT(provider_id,item_id) DO UPDATE SET `+
				`alias_text=excluded.alias_text,alias_key=excluded.alias_key`,
			id.ProviderID, id.ItemID, alias.Text, alias.Key); e != nil {
			return fmt.Errorf("save alias: %w", e)
		}
		result, e = loadAliases(ctx, tx)
		return e
	})
	return result, err
}

func (p *PreferenceStore) RemoveAlias(
	ctx context.Context, id launchable.Identity,
) (map[launchable.Identity]Alias, error) {
	if !validIdentity(id) {
		return nil, errors.New("aliases need a provider and a nonempty item ID")
	}
	var result map[launchable.Identity]Alias
	err := p.data.Write(ctx, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, "DELETE FROM alias_preferences WHERE provider_id=? AND item_id=?",
			id.ProviderID, id.ItemID); e != nil {
			return e
		}
		var e error
		result, e = loadAliases(ctx, tx)
		return e
	})
	return result, err
}

func (p *PreferenceStore) LoadDefaultBrowser(ctx context.Context) (string, error) {
	var id string
	err := p.data.Read(ctx, func(tx *sql.Tx) error {
		e := tx.QueryRowContext(ctx, "SELECT desktop_id FROM browser_preference WHERE id=1").Scan(&id)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		if !validBrowserID(id) {
			return errors.New("saved default browser ID is invalid")
		}
		return nil
	})
	return id, err
}

func (p *PreferenceStore) SaveDefaultBrowser(ctx context.Context, id string) error {
	if id != "" && !validBrowserID(id) {
		return errors.New("default browser needs a valid desktop ID")
	}
	return p.data.Write(ctx, func(tx *sql.Tx) error {
		if id == "" {
			_, err := tx.ExecContext(ctx, "DELETE FROM browser_preference WHERE id=1")
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO browser_preference(id,desktop_id) VALUES(1,?) `+
				`ON CONFLICT(id) DO UPDATE SET desktop_id=excluded.desktop_id`, id)
		if err != nil {
			return fmt.Errorf("save default browser: %w", err)
		}
		return nil
	})
}

func requireGroupCommandTarget(ctx context.Context, tx *sql.Tx, id launchable.Identity) error {
	const prefix = "shortcuts-group:"
	if id.ProviderID != "runix" || !strings.HasPrefix(id.ItemID, prefix) {
		return nil
	}
	groupID := strings.TrimPrefix(id.ItemID, prefix)
	if groupID == "" {
		return errors.New("shortcut group preference target is missing")
	}
	var exists int
	err := tx.QueryRowContext(ctx, "SELECT 1 FROM shortcut_groups WHERE id=?", groupID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("shortcut group preference target is missing")
	}
	return err
}
