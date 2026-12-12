package notes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"runix/internal/markdown"
	"runix/internal/media"
)

// PendingAttachment binds an admitted staged resource to one stable attachment identity.
// Staging remains owned by the caller, including after failed or successful saves.
type PendingAttachment struct {
	ID, Filename string
	Staged       *media.Staged
}

// Save inserts or replaces a note only when its revision matches. Blank new drafts remain unpersisted.
func (s *Store) Save(ctx context.Context, n Note) (Note, error) {
	return s.SaveWithAttachments(ctx, n, nil)
}

// SaveWithAttachments commits source, index, BLOBs and owned relations in one DATA transaction.
// Failed saves retain staging for retry; callers release staging after commit acknowledgement.
func (s *Store) SaveWithAttachments(ctx context.Context, n Note, pending []PendingAttachment) (Note, error) {
	if strings.TrimSpace(n.Title) == "" {
		return Note{}, ErrInvalidTitle
	}
	if n.ID == "" {
		var err error
		n.ID, err = NewID()
		if err != nil {
			return Note{}, err
		}
	}
	if !validID(n.ID) {
		return Note{}, errors.New("invalid note ID")
	}
	if !utf8.ValidString(n.Content) {
		return Note{}, errors.New("note content is not valid UTF-8")
	}
	if n.Revision < 0 {
		return Note{}, errors.New("invalid note revision")
	}
	doc := markdown.Analyze(n.Content)
	if doc.Error != nil {
		return Note{}, fmt.Errorf("analyze note content: %w", doc.Error)
	}
	ids := imageAttachmentIDs(doc)
	if err := validatePendingAttachments(ids, pending); err != nil {
		return Note{}, err
	}
	var changed bool
	err := s.data.Write(ctx, func(tx *sql.Tx) error {
		var current Note
		readErr := scanNote(tx.QueryRowContext(ctx,
			`SELECT id,content,title,created_ms,updated_ms,deleted_ms,revision FROM notes WHERE id=?`, n.ID), &current)
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			return readErr
		}
		if errors.Is(readErr, sql.ErrNoRows) {
			if n.Revision != 0 {
				return &ConflictError{ID: n.ID, Expected: n.Revision, Actual: 0}
			}
			stamp, stampErr := nextUpdatedMS(ctx, tx)
			if stampErr != nil {
				return stampErr
			}
			n.CreatedMS, n.UpdatedMS, n.Revision, n.DeletedMS = stamp, stamp, 1, sql.NullInt64{}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO notes(id,content,title,created_ms,updated_ms,deleted_ms,revision)
				VALUES(?,?,?,?,?,NULL,?)`, n.ID, n.Content, n.Title, n.CreatedMS, n.UpdatedMS, n.Revision); err != nil {
				return err
			}
			if err := s.saveAttachments(ctx, tx, n.ID, ids, pending); err != nil {
				return err
			}
			if err := replaceIndexAnalyzed(ctx, tx, n, doc); err != nil {
				return err
			}
			changed = true
			return nil
		}
		if current.DeletedMS.Valid {
			return ErrNotFound
		}
		if current.Revision != n.Revision {
			return &ConflictError{ID: n.ID, Expected: n.Revision, Actual: current.Revision}
		}
		if current.Content == n.Content && current.Title == n.Title && len(pending) == 0 {
			n = current
			return s.saveAttachments(ctx, tx, n.ID, ids, pending)
		}
		stamp, stampErr := nextUpdatedMS(ctx, tx)
		if stampErr != nil {
			return stampErr
		}
		n.CreatedMS, n.UpdatedMS, n.Revision, n.DeletedMS =
			current.CreatedMS, stamp, current.Revision+1, sql.NullInt64{}
		if err := s.saveAttachments(ctx, tx, n.ID, ids, pending); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE notes SET content=?,title=?,updated_ms=?,revision=? `+
				`WHERE id=? AND revision=? AND deleted_ms IS NULL`,
			n.Content, n.Title, n.UpdatedMS, n.Revision, n.ID, current.Revision); err != nil {
			return err
		}
		if err := replaceIndexAnalyzed(ctx, tx, n, doc); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err != nil {
		return Note{}, err
	}
	if changed {
		s.publish(n, "save")
	}
	return n, nil
}
