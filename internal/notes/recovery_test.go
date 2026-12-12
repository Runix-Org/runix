package notes

import (
	"database/sql"
	"strings"

	"runix/internal/markdown"
	"runix/internal/media"
)

func (s *lifecycleSuite) TestRecoverDraftPreservesLocalOwnedDetachedAndPendingImages() {
	owned := s.newAttachment()
	stagedInitial := s.stageImage()
	original, err := s.store.SaveWithAttachments(s.ctx,
		Note{Title: "Owned image", Content: "![owned](attachment://" + owned + ")"},
		[]PendingAttachment{{ID: owned, Staged: stagedInitial}})
	s.Require().NoError(err)
	stagedInitial.Release()
	s.ageAttachment(owned)
	pendingID := s.newAttachment()
	pending := s.stageImage()
	local := original
	local.Content = "local conflict\n![owned](attachment://" + owned + ")\n![new](attachment://" + pendingID + ")"
	local.Revision--

	recovered, err := s.store.recoverDraft(s.ctx, local,
		[]PendingAttachment{{ID: pendingID, Filename: "new.png", Staged: pending}})
	s.Require().NoError(err)
	s.True(strings.HasPrefix(recovered.Content, "local conflict\n"))
	s.NotEqual(original.ID, recovered.ID)
	s.Equal(int64(1), recovered.Revision)
	s.NotContains(recovered.Content, "attachment://"+owned)
	s.NotContains(recovered.Content, "attachment://"+pendingID)
	loadedOriginal, err := s.store.Get(s.ctx, original.ID)
	s.Require().NoError(err)
	s.Equal(original.Content, loadedOriginal.Content)

	ids := imageAttachmentIDs(markdown.Analyze(recovered.Content))
	s.Len(ids, 2)
	for _, id := range ids {
		var detached bool
		s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
			return tx.QueryRowContext(s.ctx,
				`SELECT detached_ms IS NOT NULL FROM note_attachments WHERE id=? AND note_id=?`,
				id, recovered.ID).Scan(&detached)
		}))
		s.False(detached)
		payload, release, readErr := s.store.media.Read(s.ctx, recovered.ID, id)
		s.Require().NoError(readErr)
		s.Equal([]byte("immutable image fixture"), payload)
		release()
	}
	pending.Release()
}

func (s *lifecycleSuite) TestRecoverBlankUnsavedDraftRemainsUnpersisted() {
	local := Note{Title: "Unsaved draft", Content: " \n\t"}
	objects, blobs, links := s.mediaCounts()
	recovered, err := s.store.recoverDraft(s.ctx, local, nil)
	s.Require().NoError(err)
	s.True(validID(recovered.ID))
	s.Equal(local.Content, recovered.Content)
	s.Zero(recovered.Revision)
	_, err = s.store.Get(s.ctx, recovered.ID)
	s.ErrorIs(err, ErrNotFound)
	afterObjects, afterBlobs, afterLinks := s.mediaCounts()
	s.Equal(objects, afterObjects)
	s.Equal(blobs, afterBlobs)
	s.Equal(links, afterLinks)
}

func (s *lifecycleSuite) TestRecoverDraftFailureRollsBackClonedRelations() {
	owned := s.newAttachment()
	stagedInitial := s.stageImage()
	original, err := s.store.SaveWithAttachments(s.ctx,
		Note{Title: "Owned image", Content: "![owned](attachment://" + owned + ")"},
		[]PendingAttachment{{ID: owned, Staged: stagedInitial}})
	s.Require().NoError(err)
	stagedInitial.Release()
	pendingID := s.newAttachment()
	staged := s.stageImage()
	local := original
	local.Content += "\n![pending](attachment://" + pendingID + ")"
	beforeObjects, beforeBlobs, beforeLinks := s.mediaCounts()
	staged.Release()
	_, err = s.store.recoverDraft(s.ctx, local, []PendingAttachment{{ID: pendingID, Staged: staged}})
	s.ErrorIs(err, media.ErrReleased)
	loaded, err := s.store.Get(s.ctx, original.ID)
	s.Require().NoError(err)
	s.Equal(original.Content, loaded.Content)
	afterObjects, afterBlobs, afterLinks := s.mediaCounts()
	s.Equal(beforeObjects, afterObjects)
	s.Equal(beforeBlobs, afterBlobs)
	s.Equal(beforeLinks, afterLinks)
}
