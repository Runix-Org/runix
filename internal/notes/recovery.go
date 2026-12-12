package notes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"runix/internal/markdown"
)

// recoverDraft preserves a conflicted local snapshot as a new note without changing its source.
func (s *Store) recoverDraft(ctx context.Context, local Note, pending []PendingAttachment) (Note, error) {
	if !utf8.ValidString(local.Content) {
		return Note{}, errors.New("note content is not valid UTF-8")
	}
	doc := markdown.Analyze(local.Content)
	if doc.Error != nil {
		return Note{}, fmt.Errorf("analyze note content: %w", doc.Error)
	}
	ids := imageAttachmentIDs(doc)
	if err := validatePendingAttachments(ids, pending); err != nil {
		return Note{}, err
	}
	newID, err := NewID()
	if err != nil {
		return Note{}, err
	}
	if local.Revision == 0 && strings.TrimSpace(local.Content) == "" {
		return Note{ID: newID, Content: local.Content, Title: local.Title}, nil
	}
	if strings.TrimSpace(local.Title) == "" {
		return Note{}, ErrInvalidTitle
	}
	remappedPending := make(map[string]string, len(pending))
	for _, attachment := range pending {
		id, idErr := NewID()
		if idErr != nil {
			return Note{}, idErr
		}
		remappedPending[attachment.ID] = id
	}
	var recovered Note
	err = s.data.Write(ctx, func(tx *sql.Tx) error {
		stamp, stampErr := nextUpdatedMS(ctx, tx)
		if stampErr != nil {
			return stampErr
		}
		recovered = Note{
			ID: newID, Content: local.Content, Title: local.Title,
			CreatedMS: stamp, UpdatedMS: stamp, Revision: 1,
		}
		if _, insertErr := tx.ExecContext(ctx,
			`INSERT INTO notes(id,content,title,created_ms,updated_ms,deleted_ms,revision) VALUES(?,?,?,?,?,NULL,1)`,
			recovered.ID, recovered.Content, recovered.Title, stamp, stamp); insertErr != nil {
			return insertErr
		}
		mapping, cloneErr := s.media.DuplicateNote(ctx, tx, local.ID, recovered.ID, ids, stamp)
		if cloneErr != nil {
			return cloneErr
		}
		for old, replacement := range remappedPending {
			mapping[old] = replacement
		}
		replacements := make(map[string]string, len(mapping))
		for _, image := range doc.Images {
			if !markdown.AttachmentURI(image.Destination) {
				continue
			}
			old := attachmentID(image.Destination)
			if replacement, ok := mapping[old]; ok {
				replacements[image.Destination] = "attachment://" + replacement
			}
		}
		if len(replacements) != 0 {
			recovered.Content, cloneErr = markdown.RewriteImages(local.Content, replacements)
			if cloneErr != nil {
				return cloneErr
			}
			if _, cloneErr = tx.ExecContext(ctx,
				`UPDATE notes SET content=? WHERE id=?`, recovered.Content, recovered.ID); cloneErr != nil {
				return cloneErr
			}
		}
		newDoc := markdown.Analyze(recovered.Content)
		if newDoc.Error != nil {
			return newDoc.Error
		}
		for _, attachment := range pending {
			object, putErr := s.media.PutStaged(ctx, tx, attachment.Staged)
			if putErr != nil {
				return putErr
			}
			if attachErr := s.media.Attach(ctx, tx, recovered.ID, remappedPending[attachment.ID], object.ID,
				attachment.Filename, stamp); attachErr != nil {
				return attachErr
			}
		}
		if syncErr := s.media.SyncNote(ctx, tx, recovered.ID, imageAttachmentIDs(newDoc), stamp); syncErr != nil {
			return syncErr
		}
		return replaceIndexAnalyzed(ctx, tx, recovered, newDoc)
	})
	if err != nil {
		return Note{}, err
	}
	s.publish(recovered, "duplicate")
	return recovered, nil
}
