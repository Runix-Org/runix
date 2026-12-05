package usage

import (
	"context"
	"errors"
	"fmt"
)

type AppearanceSnapshot struct {
	ThemeID      string
	OriginalJSON string
}

// LoadAppearanceSnapshots returns the last valid original document for each slot.
func (s *Store) LoadAppearanceSnapshots(ctx context.Context) (map[string]AppearanceSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	rows, err := s.db.QueryContext(ctx, "SELECT appearance,theme_id,original_json FROM appearance_snapshots")
	if err != nil {
		return nil, fmt.Errorf("load appearance snapshots: %w", err)
	}
	defer rows.Close()
	values := make(map[string]AppearanceSnapshot, 2)
	for rows.Next() {
		var appearance string
		var snapshot AppearanceSnapshot
		if err := rows.Scan(&appearance, &snapshot.ThemeID, &snapshot.OriginalJSON); err != nil {
			return nil, err
		}
		values[appearance] = snapshot
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return values, nil
}

// SaveAppearanceSnapshots atomically replaces both selected-slot source documents.
func (s *Store) SaveAppearanceSnapshots(ctx context.Context, values map[string]AppearanceSnapshot) error {
	if len(values) == 0 || len(values) > 2 {
		return errors.New("appearance snapshots must contain one or two slots")
	}
	for appearance, snapshot := range values {
		if (appearance != "light" && appearance != "dark") || snapshot.ThemeID == "" || snapshot.OriginalJSON == "" {
			return errors.New("appearance snapshots need a valid slot, theme ID, and original document")
		}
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
		return err
	}
	// Rollback is best-effort cleanup: Commit or the operation error determines the result.
	defer func() { _ = tx.Rollback() }()
	for appearance, snapshot := range values {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO appearance_snapshots(appearance,theme_id,original_json) VALUES(?,?,?)
			ON CONFLICT(appearance) DO UPDATE SET theme_id=excluded.theme_id,original_json=excluded.original_json`,
			appearance, snapshot.ThemeID, snapshot.OriginalJSON); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save appearance snapshots: %w", err)
	}
	return nil
}
