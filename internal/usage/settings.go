package usage

import (
	"context"
	"database/sql"
	"errors"
)

// Read borrows STATE admission for a settings transaction. Callbacks must not
// reenter the owner or retain their transaction or rows.
func (s *Store) Read(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.settingsTransaction(ctx, fn)
}

// Write publishes only after a bounded STATE settings transaction commits.
func (s *Store) Write(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.settingsTransaction(ctx, fn)
}

func (s *Store) settingsTransaction(ctx context.Context, fn func(*sql.Tx) error) error {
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
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}
