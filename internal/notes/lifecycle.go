package notes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runix/internal/launchable"
	"runix/internal/markdown"
	"runix/internal/usage"
)

// Duplicate copies Markdown into a new identity without copying user metadata.
func (s *Store) Duplicate(ctx context.Context, id string, revision int64) (Note, error) {
	if !validID(id) {
		return Note{}, errors.New("invalid note ID")
	}
	newID, err := NewID()
	if err != nil {
		return Note{}, err
	}
	var copy Note
	err = s.data.Write(ctx, func(tx *sql.Tx) error {
		var source Note
		readErr := scanNote(tx.QueryRowContext(ctx,
			`SELECT id,content,title,created_ms,updated_ms,deleted_ms,revision `+
				`FROM notes WHERE id=? AND deleted_ms IS NULL`, id), &source)
		if readErr != nil {
			if errors.Is(readErr, sql.ErrNoRows) {
				return ErrNotFound
			}
			return readErr
		}
		if source.Revision != revision {
			return &ConflictError{ID: id, Expected: revision, Actual: source.Revision}
		}
		stamp := nowMS()
		copy = Note{
			ID: newID, Content: source.Content, Title: source.Title,
			CreatedMS: stamp, UpdatedMS: stamp, Revision: 1,
		}
		if _, insertErr := tx.ExecContext(ctx,
			`INSERT INTO notes(id,content,title,created_ms,updated_ms,deleted_ms,revision) VALUES(?,?,?,?,?,NULL,1)`,
			copy.ID, copy.Content, copy.Title, copy.CreatedMS, copy.UpdatedMS); insertErr != nil {
			return insertErr
		}
		doc := markdown.Analyze(source.Content)
		if doc.Error != nil {
			return doc.Error
		}
		mapping, cloneErr := s.media.DuplicateNote(ctx, tx, source.ID, copy.ID, imageAttachmentIDs(doc), stamp)
		if cloneErr != nil {
			return cloneErr
		}
		replacements := make(map[string]string, len(mapping))
		for _, image := range doc.Images {
			if !markdown.AttachmentURI(image.Destination) {
				continue
			}
			if replacement, ok := mapping[attachmentID(image.Destination)]; ok {
				replacements[image.Destination] = "attachment://" + replacement
			}
		}
		if len(replacements) != 0 {
			copy.Content, cloneErr = markdown.RewriteImages(source.Content, replacements)
			if cloneErr != nil {
				return cloneErr
			}
			if _, cloneErr = tx.ExecContext(ctx, `UPDATE notes SET content=? WHERE id=?`,
				copy.Content, copy.ID); cloneErr != nil {
				return cloneErr
			}
		}
		return replaceIndexAnalyzed(ctx, tx, copy, doc)
	})
	if err == nil {
		s.publish(copy, "duplicate")
	}
	return copy, err
}

// SoftDelete moves an active note to trash at the expected revision.
func (s *Store) SoftDelete(ctx context.Context, id string, revision int64) (Note, error) {
	return s.setDeleted(ctx, id, revision, true)
}

// Restore returns a trashed note to the active collection.
func (s *Store) Restore(ctx context.Context, id string, revision int64) (Note, error) {
	return s.setDeleted(ctx, id, revision, false)
}

func (s *Store) setDeleted(ctx context.Context, id string, revision int64, deleting bool) (n Note, err error) {
	if !validID(id) {
		return Note{}, errors.New("invalid note ID")
	}
	kind := "restore"
	if deleting {
		kind = "delete"
	}
	err = s.data.Write(ctx, func(tx *sql.Tx) error {
		var current Note
		readErr := scanNote(tx.QueryRowContext(ctx,
			`SELECT id,content,title,created_ms,updated_ms,deleted_ms,revision FROM notes WHERE id=?`, id), &current)
		if readErr != nil {
			if errors.Is(readErr, sql.ErrNoRows) {
				return ErrNotFound
			}
			return readErr
		}
		if current.Revision != revision {
			return &ConflictError{ID: id, Expected: revision, Actual: current.Revision}
		}
		if current.DeletedMS.Valid == deleting {
			return ErrNotFound
		}
		n = current
		n.UpdatedMS = nowMS()
		if n.UpdatedMS <= current.UpdatedMS {
			n.UpdatedMS = current.UpdatedMS + 1
		}
		n.Revision++
		if deleting {
			n.DeletedMS = sql.NullInt64{Int64: n.UpdatedMS, Valid: true}
		} else {
			n.DeletedMS = sql.NullInt64{}
		}
		if _, updateErr := tx.ExecContext(ctx,
			`UPDATE notes SET updated_ms=?,deleted_ms=?,revision=? WHERE id=? AND revision=?`,
			n.UpdatedMS, nullableInt(n.DeletedMS), n.Revision, id, revision); updateErr != nil {
			return updateErr
		}
		return replaceIndex(ctx, tx, n)
	})
	if err == nil {
		s.publish(n, kind)
	}
	return n, err
}

func nullableInt(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

// CleanupError means DATA deletion committed but disposable STATE cleanup needs retry.
type CleanupError struct {
	ID  string
	Err error
}

func (e *CleanupError) Error() string {
	return fmt.Sprintf("note %s was permanently deleted, but history cleanup failed: %v", e.ID, e.Err)
}
func (e *CleanupError) Unwrap() error { return e.Err }

// Purge permanently removes a trashed note before independently cleaning STATE.
func (s *Store) Purge(ctx context.Context, id string, revision int64, state *usage.Store) error {
	if !validID(id) {
		return errors.New("invalid note ID")
	}
	var removed Note
	err := s.data.Write(ctx, func(tx *sql.Tx) error {
		if err := scanNote(tx.QueryRowContext(ctx,
			`SELECT id,content,title,created_ms,updated_ms,deleted_ms,revision `+
				`FROM notes WHERE id=? AND deleted_ms IS NOT NULL`, id), &removed); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if removed.Revision != revision {
			return &ConflictError{ID: id, Expected: revision, Actual: removed.Revision}
		}
		if err := removeIndex(ctx, tx, id); err != nil {
			return err
		}
		for _, query := range []string{
			`DELETE FROM favorite_preferences WHERE provider_id='note' AND item_id=?`,
			`DELETE FROM alias_preferences WHERE provider_id='note' AND item_id=?`,
		} {
			if _, err := tx.ExecContext(ctx, query, id); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx,
			`DELETE FROM notes WHERE id=? AND revision=? AND deleted_ms IS NOT NULL`, id, revision)
		return err
	})
	if err != nil {
		return err
	}
	s.publish(removed, "purge")
	return s.RetryCleanup(ctx, id, state)
}

// RetryCleanup confirms DATA absence while holding admission, then idempotently cleans STATE.
func (s *Store) RetryCleanup(ctx context.Context, id string, state *usage.Store) error {
	if !validID(id) {
		return errors.New("invalid note ID")
	}
	if state == nil {
		return &CleanupError{ID: id, Err: errors.New("STATE storage is unavailable; retry cleanup")}
	}
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		var exists int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM notes WHERE id=?`, id).Scan(&exists)
		if err == nil {
			return errors.New("cannot clean history while note still exists in DATA")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return state.DeleteIdentity(ctx, launchable.Identity{ProviderID: "note", ItemID: id})
	})
	if err != nil {
		return &CleanupError{ID: id, Err: err}
	}
	return nil
}
