package notes

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"runix/internal/markdown"
	"runix/internal/media"
)

// StageImage retains admitted image bytes until insertion is accepted or cancelled.
func (s *Store) StageImage(ctx context.Context, prepared media.Prepared) (*media.Staged, error) {
	return s.media.Stage(ctx, prepared)
}

// ReadMedia authorizes a relation against its separately supplied note owner.
// Active and trashed notes share this resource boundary.
func (s *Store) ReadMedia(ctx context.Context, noteID, id string) ([]byte, func(), error) {
	return s.media.Read(ctx, noteID, id)
}

func attachmentID(uri string) string {
	return strings.ToLower(strings.TrimPrefix(uri, "attachment://"))
}

func imageAttachmentIDs(doc markdown.Document) []string {
	seen := make(map[string]bool)
	var ids []string
	for _, image := range doc.Images {
		if !markdown.AttachmentURI(image.Destination) {
			continue
		}
		id := attachmentID(image.Destination)
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func validatePendingAttachments(ids []string, pending []PendingAttachment) error {
	if len(pending) == 0 {
		return nil
	}
	if len(pending) > len(ids) {
		return errors.New("pending images must each have a Markdown image reference")
	}
	referenced := make(map[string]bool, len(ids))
	for _, id := range ids {
		referenced[id] = true
	}
	seen := make(map[string]bool, len(pending))
	for _, attachment := range pending {
		if !validID(attachment.ID) || !referenced[attachment.ID] || seen[attachment.ID] || attachment.Staged == nil {
			return errors.New("pending image has an invalid, missing or repeated attachment ID")
		}
		seen[attachment.ID] = true
	}
	return nil
}

func (s *Store) saveAttachments(
	ctx context.Context, tx *sql.Tx, noteID string, ids []string, pending []PendingAttachment,
) error {
	stamp := nowMS()
	for _, attachment := range pending {
		object, err := s.media.PutStaged(ctx, tx, attachment.Staged)
		if err != nil {
			return err
		}
		if err := s.media.Attach(ctx, tx, noteID, attachment.ID, object.ID, attachment.Filename, stamp); err != nil {
			return err
		}
	}
	return s.media.SyncNote(ctx, tx, noteID, ids, stamp)
}
