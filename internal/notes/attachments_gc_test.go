package notes

import (
	"database/sql"
	"time"
)

func (s *lifecycleSuite) ageAttachment(id string) {
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.ctx, `UPDATE note_attachments SET detached_ms=? WHERE id=?`,
			time.Now().Add(-48*time.Hour).UnixMilli(), id)
		return err
	}))
}

func (s *lifecycleSuite) TestDraftSessionHoldCoversFutureImagesAndGraceAfterRelease() {
	draftID := s.newAttachment()
	release, err := s.store.media.HoldNote(s.ctx, draftID)
	s.Require().NoError(err)
	defer func() { s.Require().NoError(release.Release()) }()
	id := s.newAttachment()
	staged := s.stageImage()
	note, err := s.store.SaveWithAttachments(s.ctx,
		Note{ID: draftID, Title: "Image", Content: "![image](attachment://" + id + ")"},
		[]PendingAttachment{{ID: id, Staged: staged}})
	s.Require().NoError(err)
	staged.Release()
	note.Content = "removed, but Undo can restore the image"
	_, err = s.store.Save(s.ctx, note)
	s.Require().NoError(err)
	s.ageAttachment(id)
	now := time.Now().UnixMilli()
	links, objects, err := s.store.media.CollectUnused(s.ctx, now, 128, 64)
	s.Require().NoError(err)
	s.Zero(links)
	s.Zero(objects)
	s.Require().NoError(release.Release())
	links, objects, err = s.store.media.CollectUnused(s.ctx, now+time.Hour.Milliseconds(), 128, 64)
	s.Require().NoError(err)
	s.Zero(links, "24-hour grace starts after the last live Undo holder releases")
	s.Zero(objects)
	links, objects, err = s.store.media.CollectUnused(s.ctx, now+(48*time.Hour).Milliseconds(), 128, 64)
	s.Require().NoError(err)
	s.Equal(1, links)
	s.Equal(1, objects)
}

func (s *lifecycleSuite) TestUndoSaveRacingCollectorPreservesOwnedImageAndSource() {
	id := s.newAttachment()
	staged := s.stageImage()
	original := "![image](attachment://" + id + ")"
	note, err := s.store.SaveWithAttachments(s.ctx, Note{Title: "Original", Content: original},
		[]PendingAttachment{{ID: id, Staged: staged}})
	s.Require().NoError(err)
	staged.Release()
	release, err := s.store.media.HoldNote(s.ctx, note.ID)
	s.Require().NoError(err)
	defer func() { s.Require().NoError(release.Release()) }()
	note.Content = "image removed"
	note, err = s.store.Save(s.ctx, note)
	s.Require().NoError(err)
	s.ageAttachment(id)
	note.Content = original
	start := make(chan struct{})
	saveDone := make(chan error, 1)
	type collection struct {
		links, objects int
		err            error
	}
	gcDone := make(chan collection, 1)
	go func() {
		<-start
		_, saveErr := s.store.Save(s.ctx, note)
		saveDone <- saveErr
	}()
	go func() {
		<-start
		links, objects, gcErr := s.store.media.CollectUnused(s.ctx, time.Now().UnixMilli(), 128, 64)
		gcDone <- collection{links, objects, gcErr}
	}()
	close(start)
	s.Require().NoError(<-saveDone)
	collected := <-gcDone
	s.Require().NoError(collected.err)
	s.Zero(collected.links)
	s.Zero(collected.objects)
	loaded, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(original, loaded.Content)
	s.False(s.detached(id))
	payload, releaseRead, err := s.store.media.Read(s.ctx, note.ID, id)
	s.Require().NoError(err)
	defer releaseRead()
	s.Equal([]byte("immutable image fixture"), payload)
}
