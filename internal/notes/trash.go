package notes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"runix/internal/launchable"
	"runix/internal/search"
	"runix/internal/usage"
)

// RetentionPolicy is the number of days a deleted note remains in trash; zero means never purge.
type RetentionPolicy int

const (
	RetentionNever  RetentionPolicy = 0
	Retention7Days  RetentionPolicy = 7
	Retention30Days RetentionPolicy = 30
	Retention90Days RetentionPolicy = 90
	trashBatchLimit                 = 100

	retentionSettingKey = "notes.retention_days"
	cleanupSettingKey   = "notes.pending_cleanup"
)

// RetentionProposal captures the exact trash identities shown for confirmation.
type RetentionProposal struct {
	Policy   RetentionPolicy
	Previous RetentionPolicy
	Notes    []Note
}

// ProposeRetention captures all currently eligible notes before the user confirms.
func (s *Store) ProposeRetention(ctx context.Context, policy RetentionPolicy) (RetentionProposal, error) {
	if !validRetention(policy) {
		return RetentionProposal{}, errors.New("invalid Notes retention policy")
	}
	proposal := RetentionProposal{Policy: policy}
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		previous, err := retentionInTx(ctx, tx)
		if err != nil {
			return err
		}
		proposal.Previous = previous
		if !retentionShortens(policy, previous) {
			return nil
		}
		proposal.Notes, err = captureEligible(ctx, tx, retentionCutoff(policy, time.Now().UTC()), int(^uint(0)>>1))
		return err
	})
	return proposal, err
}

// ConfirmRetention atomically validates and purges exactly the proposed rows with the new policy.
func (s *Store) ConfirmRetention(ctx context.Context, proposal RetentionProposal, state *usage.Store) error {
	if !validRetention(proposal.Policy) || !validRetention(proposal.Previous) {
		return errors.New("invalid Notes retention proposal")
	}
	if !retentionShortens(proposal.Policy, proposal.Previous) && len(proposal.Notes) > 0 {
		return errors.New("retention proposal includes notes that were not eligible for confirmation")
	}
	ids := make(map[string]struct{}, len(proposal.Notes))
	for _, note := range proposal.Notes {
		if !validID(note.ID) {
			return errors.New("invalid note ID in retention proposal")
		}
		if _, ok := ids[note.ID]; ok {
			return errors.New("duplicate note in retention proposal")
		}
		ids[note.ID] = struct{}{}
	}
	unlock, err := s.lockEditors(ids)
	if err != nil {
		return err
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	removed := make([]Note, 0, len(proposal.Notes))
	err = s.data.Write(ctx, func(tx *sql.Tx) error {
		current, retentionErr := retentionInTx(ctx, tx)
		if retentionErr != nil {
			return retentionErr
		}
		if current != proposal.Previous {
			return errors.New("the Notes retention policy changed; review the new proposal")
		}
		cutoff := retentionCutoff(proposal.Policy, time.Now().UTC())
		if retentionShortens(proposal.Policy, current) {
			var eligible int
			if countErr := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM notes WHERE deleted_ms IS NOT NULL AND deleted_ms<=?`,
				cutoff).Scan(&eligible); countErr != nil {
				return countErr
			}
			if eligible != len(proposal.Notes) {
				return errors.New("eligible trash changed; review the new retention proposal")
			}
		}
		for _, expected := range proposal.Notes {
			var note Note
			if scanErr := scanTrashNote(tx.QueryRowContext(ctx,
				`SELECT id,title,created_ms,updated_ms,deleted_ms,revision FROM notes `+
					`WHERE id=? AND deleted_ms IS NOT NULL`, expected.ID), &note); scanErr != nil {
				if errors.Is(scanErr, sql.ErrNoRows) {
					return ErrNotFound
				}
				return scanErr
			}
			if note.Revision != expected.Revision {
				return &ConflictError{ID: note.ID, Expected: expected.Revision, Actual: note.Revision}
			}
			if note.DeletedMS.Int64 > cutoff {
				return errors.New("a proposed note is no longer eligible for retention purge")
			}
			removed = append(removed, note)
		}
		if purgeErr := purgeCaptured(ctx, tx, removed); purgeErr != nil {
			return purgeErr
		}
		if receiptErr := addCleanupReceipts(ctx, tx, removed); receiptErr != nil {
			return receiptErr
		}
		value, _ := json.Marshal(proposal.Policy)
		_, saveErr := tx.ExecContext(ctx,
			`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			retentionSettingKey, string(value))
		return saveErr
	})
	unlock()
	locked = false
	if err != nil {
		return err
	}
	for _, note := range removed {
		s.publish(note, "purge")
	}
	return s.cleanReceipts(ctx, removed, state)
}

// RetentionConfirmationError reports how many trashed notes the requested policy would purge.
type RetentionConfirmationError struct{ Eligible int }

func (e *RetentionConfirmationError) Error() string {
	return fmt.Sprintf("retention change would permanently delete %d trashed notes; confirmation required", e.Eligible)
}

// IsRetentionConfirmation reports whether a retention change needs a captured proposal.
func IsRetentionConfirmation(err error) bool {
	var confirmation *RetentionConfirmationError
	return errors.As(err, &confirmation)
}

// Retention returns the DATA-backed Notes retention preference (30 days when unset).
func (s *Store) Retention(ctx context.Context) (RetentionPolicy, error) {
	var policy RetentionPolicy
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		var readErr error
		policy, readErr = retentionInTx(ctx, tx)
		return readErr
	})
	return policy, err
}

// SetRetention persists a policy when no existing trash becomes eligible.
// If confirmation is needed, use ProposeRetention and ConfirmRetention for the exact captured rows.
func (s *Store) SetRetention(ctx context.Context, policy RetentionPolicy) (int, error) {
	if !validRetention(policy) {
		return 0, errors.New("invalid Notes retention policy")
	}
	eligible := 0
	err := s.data.Write(ctx, func(tx *sql.Tx) error {
		current, err := retentionInTx(ctx, tx)
		if err != nil {
			return err
		}
		if retentionShortens(policy, current) {
			if countErr := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM notes WHERE deleted_ms IS NOT NULL AND deleted_ms<=?`,
				retentionCutoff(policy, time.Now().UTC())).Scan(&eligible); countErr != nil {
				return countErr
			}
			if eligible > 0 {
				return &RetentionConfirmationError{Eligible: eligible}
			}
		}
		encoded, _ := json.Marshal(policy)
		_, err = tx.ExecContext(ctx,
			`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
			retentionSettingKey, string(encoded))
		return err
	})
	return eligible, err
}

func validRetention(policy RetentionPolicy) bool {
	return policy == RetentionNever || policy == Retention7Days ||
		policy == Retention30Days || policy == Retention90Days
}

func retentionInTx(ctx context.Context, tx *sql.Tx) (RetentionPolicy, error) {
	policy := Retention30Days
	var value string
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, retentionSettingKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return policy, nil
	}
	if err != nil {
		return 0, err
	}
	if err = json.Unmarshal([]byte(value), &policy); err != nil || !validRetention(policy) {
		return 0, errors.New("invalid Notes retention setting")
	}
	return policy, nil
}

func retentionCutoff(policy RetentionPolicy, now time.Time) int64 {
	return now.UTC().Add(-time.Duration(policy) * 24 * time.Hour).UnixMilli()
}

func retentionShortens(next, current RetentionPolicy) bool {
	return next != RetentionNever && (current == RetentionNever || next < current)
}

// ListTrash returns bounded, title-filtered metadata ordered newest deletion first.
func (s *Store) ListTrash(ctx context.Context, query string, offset, limit int) ([]Note, error) {
	if offset < 0 || limit < 0 {
		return nil, errors.New("trash offset and limit must not be negative")
	}
	normalized, err := normalizeTrashQuery(query)
	if err != nil {
		return nil, err
	}
	if limit == 0 || limit > 100 {
		limit = 100
	}
	var result []Note
	err = s.data.Read(ctx, func(tx *sql.Tx) error {
		var readErr error
		result, readErr = listTrashInTx(ctx, tx, normalized, offset, limit)
		return readErr
	})
	return result, err
}

// CaptureTrash captures all matching trash identities and revisions in one DATA read snapshot.
// It returns metadata only, so an Empty Trash confirmation cannot drift between pages.
func (s *Store) CaptureTrash(ctx context.Context, query string) ([]Note, error) {
	normalized, err := normalizeTrashQuery(query)
	if err != nil {
		return nil, err
	}
	var result []Note
	err = s.data.Read(ctx, func(tx *sql.Tx) error {
		var readErr error
		result, readErr = listTrashInTx(ctx, tx, normalized, 0, 0)
		return readErr
	})
	return result, err
}

func normalizeTrashQuery(query string) (string, error) {
	if len(query) > 256 || !utf8.ValidString(query) {
		return "", errors.New("trash search must be valid UTF-8 and at most 256 bytes")
	}
	return searchNormalize(query), nil
}

func listTrashInTx(ctx context.Context, tx *sql.Tx, query string, offset, limit int) ([]Note, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,title,created_ms,updated_ms,deleted_ms,revision FROM notes
		WHERE deleted_ms IS NOT NULL ORDER BY deleted_ms DESC,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []Note
	var records []search.Record
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var note Note
		if err := rows.Scan(&note.ID, &note.Title, &note.CreatedMS, &note.UpdatedMS,
			&note.DeletedMS, &note.Revision); err != nil {
			return nil, err
		}
		notes = append(notes, note)
		records = append(records, search.Record{ID: note.ID, Title: note.Title})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var layoutIDs map[string]struct{}
	if query != "" && !hasTechnicalPunctuation(query) {
		layoutIDs = layoutTitleMatches(ctx, query, records, "")
	}
	result := make([]Note, 0, min(limit, 100))
	matched := 0
	for _, note := range notes {
		_, repaired := layoutIDs[note.ID]
		if !strings.Contains(searchNormalize(note.Title), query) && !repaired {
			continue
		}
		if matched < offset {
			matched++
			continue
		}
		result = append(result, note)
		if limit > 0 && len(result) >= limit {
			break
		}
	}
	return result, nil
}

// PurgeBatch atomically deletes captured trashed identities after revision validation.
// BLOBs are intentionally retained for shared owners and media garbage collection.
func (s *Store) PurgeBatch(ctx context.Context, captured []Note, state *usage.Store) error {
	if len(captured) == 0 {
		return nil
	}
	ids := make(map[string]struct{}, len(captured))
	for _, note := range captured {
		if !validID(note.ID) {
			return errors.New("invalid note ID")
		}
		if _, ok := ids[note.ID]; ok {
			return errors.New("duplicate note in purge batch")
		}
		ids[note.ID] = struct{}{}
	}
	unlock, err := s.lockEditors(ids)
	if err != nil {
		return err
	}
	locked := true
	defer func() {
		if locked {
			unlock()
		}
	}()
	removed := make([]Note, 0, len(captured))
	err = s.data.Write(ctx, func(tx *sql.Tx) error {
		for _, expected := range captured {
			var current Note
			if scanErr := scanTrashNote(tx.QueryRowContext(ctx,
				`SELECT id,title,created_ms,updated_ms,deleted_ms,revision FROM notes `+
					`WHERE id=? AND deleted_ms IS NOT NULL`, expected.ID), &current); scanErr != nil {
				if errors.Is(scanErr, sql.ErrNoRows) {
					return ErrNotFound
				}
				return scanErr
			}
			if current.Revision != expected.Revision {
				return &ConflictError{ID: expected.ID, Expected: expected.Revision, Actual: current.Revision}
			}
			removed = append(removed, current)
		}
		if purgeErr := purgeCaptured(ctx, tx, removed); purgeErr != nil {
			return purgeErr
		}
		return addCleanupReceipts(ctx, tx, removed)
	})
	unlock()
	locked = false
	if err != nil {
		return err
	}
	for _, note := range removed {
		s.publish(note, "purge")
	}
	return s.cleanReceipts(ctx, removed, state)
}

func purgeCaptured(ctx context.Context, tx *sql.Tx, removed []Note) error {
	for _, note := range removed {
		if err := removeIndex(ctx, tx, note.ID); err != nil {
			return err
		}
		for _, query := range []string{
			`DELETE FROM favorite_preferences WHERE provider_id='note' AND item_id=?`,
			`DELETE FROM alias_preferences WHERE provider_id='note' AND item_id=?`,
		} {
			if _, err := tx.ExecContext(ctx, query, note.ID); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx,
			`DELETE FROM notes WHERE id=? AND revision=? AND deleted_ms IS NOT NULL`, note.ID, note.Revision)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrNotFound
		}
	}
	return nil
}

type cleanupReceipts struct {
	IDs []string `json:"ids"`
}

func addCleanupReceipts(ctx context.Context, tx *sql.Tx, notes []Note) error {
	if len(notes) == 0 {
		return nil
	}
	ids := make([]string, 0, len(notes))
	var encoded string
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, cleanupSettingKey).Scan(&encoded)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var pending cleanupReceipts
		if err = json.Unmarshal([]byte(encoded), &pending); err != nil {
			return errors.New("invalid pending Notes cleanup receipts")
		}
		ids = append(ids, pending.IDs...)
	}
	seen := make(map[string]bool, len(ids)+len(notes))
	for _, id := range ids {
		seen[id] = true
	}
	for _, note := range notes {
		if !seen[note.ID] {
			ids = append(ids, note.ID)
			seen[note.ID] = true
		}
	}
	value, err := json.Marshal(cleanupReceipts{IDs: ids})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		cleanupSettingKey, string(value))
	return err
}

func (s *Store) cleanReceipts(ctx context.Context, removed []Note, state *usage.Store) error {
	if state == nil {
		if len(removed) == 0 {
			return nil
		}
		return &CleanupError{ID: removed[0].ID, Err: errors.New("STATE storage is unavailable; retry cleanup")}
	}
	for _, note := range removed {
		if err := state.DeleteIdentity(ctx, launchable.Identity{ProviderID: "note", ItemID: note.ID}); err != nil {
			return &CleanupError{ID: note.ID, Err: err}
		}
		if err := s.removeCleanupReceipt(ctx, note.ID); err != nil {
			return &CleanupError{ID: note.ID, Err: err}
		}
	}
	return nil
}

func (s *Store) removeCleanupReceipt(ctx context.Context, id string) error {
	return s.data.Write(ctx, func(tx *sql.Tx) error {
		var encoded string
		err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, cleanupSettingKey).Scan(&encoded)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var pending cleanupReceipts
		if err = json.Unmarshal([]byte(encoded), &pending); err != nil {
			return err
		}
		ids := pending.IDs[:0]
		for _, value := range pending.IDs {
			if value != id {
				ids = append(ids, value)
			}
		}
		if len(ids) == 0 {
			_, err = tx.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, cleanupSettingKey)
			return err
		}
		value, err := json.Marshal(cleanupReceipts{IDs: ids})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE settings SET value=? WHERE key=?`, string(value), cleanupSettingKey)
		return err
	})
}

func (s *Store) lockEditors(ids map[string]struct{}) (func(), error) {
	s.editorsMu.Lock()
	e := s.editors
	if e == nil {
		return s.editorsMu.Unlock, nil
	}
	e.mu.Lock()
	for id := range ids {
		if e.sessions[id] != nil {
			e.mu.Unlock()
			s.editorsMu.Unlock()
			return nil, fmt.Errorf("note %s has an active editor session", id)
		}
	}
	return func() { e.mu.Unlock(); s.editorsMu.Unlock() }, nil
}

// RunRetention processes at most one bounded batch under nonblocking DATA admission.

// RetryPendingCleanup retries persisted STATE cleanup receipts after a prior committed purge.
func (s *Store) RetryPendingCleanup(ctx context.Context, state *usage.Store, limit int) error {
	if state == nil {
		return errors.New("STATE storage is unavailable")
	}
	if limit <= 0 || limit > trashBatchLimit {
		limit = trashBatchLimit
	}
	var ids []string
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		var encoded string
		err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, cleanupSettingKey).Scan(&encoded)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var pending cleanupReceipts
		if err := json.Unmarshal([]byte(encoded), &pending); err != nil {
			return errors.New("invalid pending Notes cleanup receipts")
		}
		if len(pending.IDs) > limit {
			pending.IDs = pending.IDs[:limit]
		}
		ids = append(ids, pending.IDs...)
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.RetryCleanup(ctx, id, state); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) RunRetention(ctx context.Context, state *usage.Store) (int, error) {
	if state == nil {
		return 0, errors.New("STATE storage is unavailable")
	}
	if err := s.RetryPendingCleanup(ctx, state, trashBatchLimit); err != nil {
		return 0, err
	}
	s.editorsMu.Lock()
	editors := s.editors
	if editors != nil {
		editors.mu.Lock()
		if len(editors.sessions) != 0 {
			editors.mu.Unlock()
			s.editorsMu.Unlock()
			return 0, nil
		}
	}
	locked := true
	defer func() {
		if locked {
			if editors != nil {
				editors.mu.Unlock()
			}
			s.editorsMu.Unlock()
		}
	}()
	var removed []Note
	admitted, err := s.data.BackgroundWrite(ctx, func(tx *sql.Tx) error {
		policy, err := retentionInTx(ctx, tx)
		if err != nil || policy == RetentionNever {
			return err
		}
		removed, err = captureEligible(ctx, tx, retentionCutoff(policy, time.Now().UTC()), trashBatchLimit)
		if err != nil {
			return err
		}
		if len(removed) == 0 {
			return nil
		}
		if err = purgeCaptured(ctx, tx, removed); err != nil {
			return err
		}
		return addCleanupReceipts(ctx, tx, removed)
	})
	if editors != nil {
		editors.mu.Unlock()
	}
	s.editorsMu.Unlock()
	locked = false
	if err != nil || !admitted {
		return 0, err
	}
	for _, note := range removed {
		s.publish(note, "purge")
	}
	return len(removed), s.cleanReceipts(ctx, removed, state)
}

func captureEligible(ctx context.Context, tx *sql.Tx, cutoff int64, limit int) ([]Note, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id,title,created_ms,updated_ms,deleted_ms,revision FROM notes `+
			`WHERE deleted_ms IS NOT NULL AND deleted_ms<=? ORDER BY deleted_ms,id LIMIT ?`, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []Note
	for rows.Next() {
		var note Note
		if err := rows.Scan(&note.ID, &note.Title, &note.CreatedMS, &note.UpdatedMS,
			&note.DeletedMS, &note.Revision); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func scanTrashNote(row *sql.Row, note *Note) error {
	return row.Scan(&note.ID, &note.Title, &note.CreatedMS, &note.UpdatedMS, &note.DeletedMS, &note.Revision)
}
