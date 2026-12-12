package notes

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"runix/internal/media"
)

func (s *editorSuite) insertImage(session *Session) (string, string) {
	s.T().Helper()
	s.Require().NoError(session.EditTitle("Image note"))
	prepared, err := media.Prepare([]byte("editor image bytes"), "png", 2, 3)
	s.Require().NoError(err)
	staged, err := s.store.media.Stage(s.ctx, prepared)
	s.Require().NoError(err)
	id, err := NewID()
	s.Require().NoError(err)
	preparation, err := session.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	defer preparation.Finish()
	source := "![image](attachment://" + id + ")"
	s.Require().NoError(preparation.Complete(source, []PendingAttachment{{ID: id, Staged: staged}}))
	return source, id
}

func (s *editorSuite) stagedBytes() int64 {
	runtime := s.data.MediaAdmission()
	runtime.Mu.Lock()
	defer runtime.Mu.Unlock()
	return runtime.StagedBytes
}

func (s *editorSuite) TestUncommittedImageSurvivesRemovalUndoAndSaveFailure() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	source, id := s.insertImage(session)
	liveBytes, liveRelease, err := session.ReadMedia(s.ctx, id)
	s.Require().NoError(err)
	s.Equal([]byte("editor image bytes"), liveBytes)
	liveRelease()
	liveBytes[0] = 'X'
	other, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	_, _, err = other.ReadMedia(s.ctx, id)
	s.ErrorIs(err, media.ErrNotFound)
	s.Require().NoError(other.Close(s.ctx, true))
	originalSave := s.owner.save
	injected := errors.New("image save failed")
	s.owner.save = func(context.Context, Note, []PendingAttachment) (Note, error) { return Note{}, injected }
	s.ErrorIs(session.Flush(s.ctx), injected)
	s.Equal(source, session.Snapshot().Content)
	s.Equal(int64(len("editor image bytes")), s.stagedBytes())
	s.owner.save = originalSave
	s.Require().NoError(session.Edit("image removed before its first commit"))
	s.Require().NoError(session.Flush(s.ctx))
	s.Equal(int64(len("editor image bytes")), s.stagedBytes(), "native Undo still owns the pending bytes")
	s.Require().NoError(session.Edit(source))
	s.Require().NoError(session.Flush(s.ctx))
	s.Zero(s.stagedBytes())
	payload, release, err := session.ReadMedia(s.ctx, id)
	s.Require().NoError(err)
	s.Equal([]byte("editor image bytes"), payload)
	release()
}

func (s *editorSuite) TestSessionCloseReleasesUndoReadAndPendingHolds() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	_, id := s.insertImage(session)
	s.Require().NoError(session.Flush(s.ctx))
	payload, releaseRead, err := session.ReadMedia(s.ctx, id)
	s.Require().NoError(err)
	s.Equal([]byte("editor image bytes"), payload)
	s.Require().NoError(session.Edit("removed image"))
	s.Require().NoError(session.Flush(s.ctx))
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE note_attachments SET detached_ms=? WHERE id=?`,
			time.Now().Add(-48*time.Hour).UnixMilli(), id)
		return updateErr
	}))
	links, objects, err := s.store.media.CollectUnused(s.ctx, time.Now().UnixMilli(), 128, 64)
	s.Require().NoError(err)
	s.Zero(links)
	s.Zero(objects)
	s.Require().NoError(session.Close(s.ctx, false))
	releaseRead() // Explicit release remains harmless after session-owned cleanup.
	links, objects, err = s.store.media.CollectUnused(s.ctx, time.Now().Add(48*time.Hour).UnixMilli(), 128, 64)
	s.Require().NoError(err)
	s.Equal(1, links)
	s.Equal(1, objects)
	draft, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.insertImage(draft)
	s.Positive(s.stagedBytes())
	s.Require().NoError(draft.Close(s.ctx, true))
	s.Zero(s.stagedBytes())
	_, err = s.store.Get(s.ctx, draft.Snapshot().Note.ID)
	s.ErrorIs(err, ErrNotFound)
}

func (s *editorSuite) TestOverdueSaveCoalescesLatestSourceWithoutParallelCommits() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Snapshots"))
	s.Require().NoError(session.Edit("first snapshot"))
	started := make(chan struct{})
	release := make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	var calls, active atomic.Int32
	var overlap atomic.Bool
	original := s.owner.save
	s.owner.save = func(ctx context.Context, n Note, pending []PendingAttachment) (Note, error) {
		if active.Add(1) != 1 {
			overlap.Store(true)
		}
		defer active.Add(-1)
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return original(ctx, n, pending)
	}
	flushDone := make(chan error, 1)
	go func() { flushDone <- session.Flush(s.ctx) }()
	<-started
	s.Require().NoError(session.Edit("second snapshot"))
	s.Require().NoError(session.Edit("latest snapshot"))
	unblock.Do(func() { close(release) })
	s.NoError(<-flushDone)
	s.NoError(session.Flush(s.ctx))
	snapshot := session.Snapshot()
	s.Equal("latest snapshot", snapshot.Content)
	s.Equal("latest snapshot", snapshot.Note.Content)
	s.Equal(int64(2), snapshot.Note.Revision)
	s.Equal(int32(2), calls.Load())
	s.False(overlap.Load())
	committed, err := s.store.Get(s.ctx, snapshot.Note.ID)
	s.Require().NoError(err)
	s.Equal("latest snapshot", committed.Content)
}

func (s *editorSuite) TestConfirmedDiscardJoinsAdmittedCommitWithoutSavingLaterInput() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Admitted"))
	s.Require().NoError(session.Edit("admitted snapshot"))
	started := make(chan struct{})
	release := make(chan struct{})
	var unblock sync.Once
	defer unblock.Do(func() { close(release) })
	var calls atomic.Int32
	original := s.owner.save
	s.owner.save = func(ctx context.Context, n Note, pending []PendingAttachment) (Note, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return original(ctx, n, pending)
	}
	flushDone := make(chan error, 1)
	go func() { flushDone <- session.Flush(s.ctx) }()
	<-started
	s.Require().NoError(session.Edit("discard only this later input"))
	preparation, err := session.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	defer preparation.Finish()
	closed := make(chan error, 1)
	go func() { closed <- session.Close(s.ctx, true) }()
	<-preparation.Context.Done()
	s.ErrorIs(session.Flush(s.ctx), ErrEditorPaused)
	preparation.Finish()
	unblock.Do(func() { close(release) })
	s.Require().NoError(<-closed)
	s.Error(<-flushDone)
	committed, err := s.store.Get(s.ctx, session.Snapshot().Note.ID)
	s.Require().NoError(err)
	s.Equal("admitted snapshot", committed.Content)
	s.Equal(int64(1), committed.Revision)
	s.Equal(int32(1), calls.Load())
	s.ErrorIs(session.Edit("closed input"), ErrEditorClosed)
}
