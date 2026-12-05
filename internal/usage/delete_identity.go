package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runix/internal/launchable"
)

// DeleteIdentity removes disposable usage and query learning after content deletion.
// This idempotent STATE commit cannot undo a separately committed DATA deletion.
func (s *Store) DeleteIdentity(ctx context.Context, identity launchable.Identity) error {
	if !validIdentity(identity) {
		return errors.New("history cleanup needs a valid provider and a nonempty item ID")
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin deleted item history cleanup: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err = deleteIdentity(ctx, tx, identity); err != nil {
		return fmt.Errorf("delete item history: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit deleted item history cleanup: %w", err)
	}
	return nil
}

func deleteIdentity(ctx context.Context, tx *sql.Tx, identity launchable.Identity) error {
	for _, statement := range []string{
		"DELETE FROM launch_usage WHERE provider_id=? AND item_id=?",
		"DELETE FROM query_preferences WHERE provider_id=? AND item_id=?",
	} {
		if _, err := tx.ExecContext(ctx, statement, identity.ProviderID, identity.ItemID); err != nil {
			return err
		}
	}
	return nil
}
