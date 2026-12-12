package notes

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	_ "modernc.org/sqlite"
	"runix/internal/datadb"
	"runix/internal/media"
)

type editorSuite struct {
	suite.Suite
	ctx   context.Context
	data  *datadb.Store
	store *Store
	owner *Editors
}

func TestEditorSuite(t *testing.T) { suite.Run(t, new(editorSuite)) }

func (s *editorSuite) SetupTest() {
	s.ctx = context.Background()
	root := s.T().TempDir()
	var err error
	s.data, err = datadb.Open(s.ctx, datadb.Environment{DataHome: filepath.Join(root, "data"), Home: root})
	s.Require().NoError(err)
	s.store, err = Open(s.ctx, s.data, nil)
	s.Require().NoError(err)
	s.owner = s.store.Editors()
}

func (s *editorSuite) TearDownTest() {
	s.owner.mu.Lock()
	sessions := make([]*Session, 0, len(s.owner.sessions))
	for _, session := range s.owner.sessions {
		sessions = append(sessions, session)
	}
	s.owner.mu.Unlock()
	for _, session := range sessions {
		s.Require().NoError(session.Close(s.ctx, true))
	}
	s.Require().NoError(s.owner.Shutdown(s.ctx))
	s.Require().NoError(s.data.Close(s.ctx))
}

func (s *editorSuite) TestExplicitSavePersistsWorkingTitleAndDirtyReversion() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Draft title"))
	s.Require().NoError(session.Edit("draft body"))
	s.Equal("Draft title", session.Snapshot().Title)
	s.Equal("", session.Snapshot().Note.Title)
	s.Equal(Dirty, session.Snapshot().State)
	s.Require().NoError(session.Flush(s.ctx))
	snapshot := session.Snapshot()
	s.Equal("Draft title", snapshot.Title)
	s.Equal("Draft title", snapshot.Note.Title)
	s.Equal("draft body", snapshot.Note.Content)

	s.Require().NoError(session.Edit("temporary"))
	s.Require().NoError(session.Edit("draft body"))
	s.Equal(Clean, session.Snapshot().State)
	s.Equal(snapshot.Note.Revision, session.Snapshot().Note.Revision)
}

func (s *editorSuite) TestCloseWithoutDiscardRefusesDirtySession() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Untitled"))
	s.Require().NoError(session.Edit("unsaved"))
	s.Error(session.Close(s.ctx, false))
	s.Equal(Dirty, session.Snapshot().State)
	s.Equal("", session.Snapshot().Note.Title)
}

func (s *editorSuite) TestExplicitSaveCommitsLatestLocalTextAndReusesDraft() {
	first, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	id := first.Snapshot().Note.ID
	s.NotEmpty(id)
	second, err := s.owner.Open(s.ctx, id)
	s.Require().NoError(err)
	s.Same(first, second)

	s.Require().NoError(first.EditTitle("Latest"))
	s.Require().NoError(first.Edit("first"))
	s.Require().NoError(first.Edit("latest"))
	s.NoError(first.Flush(s.ctx))
	snapshot := first.Snapshot()
	s.Equal("latest", snapshot.Content)
	s.Equal("latest", snapshot.Note.Content)
	s.Equal(uint64(3), snapshot.Sequence)
	s.Equal(int64(1), snapshot.Note.Revision)

	reopened, err := s.owner.Open(s.ctx, id)
	s.Require().NoError(err)
	s.Same(first, reopened)
}

func (s *editorSuite) TestFlushWaitsForSaveAndCancellationDoesNotLoseLocalText() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Pending"))
	s.Require().NoError(session.Edit("pending text"))
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	s.T().Cleanup(unblock)
	originalSave := s.owner.save
	s.owner.save = func(ctx context.Context, note Note, pending []PendingAttachment) (Note, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-release
		return originalSave(ctx, note, pending)
	}

	flushCtx, cancel := context.WithCancel(s.ctx)
	flushDone := make(chan error, 1)
	go func() { flushDone <- session.Flush(flushCtx) }()
	<-started
	cancel()
	s.Error(<-flushDone)
	s.Equal("pending text", session.Snapshot().Content)
	s.Equal(Saving, session.Snapshot().State)

	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- s.owner.Shutdown(s.ctx) }()
	unblock()
	s.NoError(<-shutdownDone)
	s.Equal("pending text", session.Snapshot().Note.Content)
	s.Equal("pending text", session.Snapshot().Content)
	s.Equal(int64(1), session.Snapshot().Note.Revision)
}

func (s *editorSuite) TestFailedSaveRetainsSourceUntilExplicitRetry() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Retained"))
	s.Require().NoError(session.Edit("retained source"))
	calls := 0
	originalSave := s.owner.save
	s.owner.save = func(ctx context.Context, note Note, pending []PendingAttachment) (Note, error) {
		calls++
		if calls == 1 {
			return Note{}, context.DeadlineExceeded
		}
		return originalSave(ctx, note, pending)
	}
	s.ErrorIs(session.Flush(s.ctx), context.DeadlineExceeded)
	failure := session.Snapshot()
	s.Equal("retained source", failure.Content)
	s.Equal("", failure.Note.Content)
	s.Equal(context.DeadlineExceeded, failure.Err)
	s.Equal(1, calls)

	s.NoError(session.Flush(s.ctx))
	snapshot := session.Snapshot()
	s.Equal("retained source", snapshot.Content)
	s.Equal("retained source", snapshot.Note.Content)
	s.Equal(int64(1), snapshot.Note.Revision)
	s.Equal(2, calls)
}

func (s *editorSuite) TestDelayedCompletionCannotAcknowledgeNewerEdit() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Snapshot"))
	s.Require().NoError(session.Edit("saving snapshot"))
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce, startOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	s.T().Cleanup(unblock)
	originalSave := s.owner.save
	saveCalls := 0
	s.owner.save = func(ctx context.Context, note Note, pending []PendingAttachment) (Note, error) {
		saveCalls++
		if saveCalls == 1 {
			startOnce.Do(func() { close(started) })
			<-release
		}
		return originalSave(ctx, note, pending)
	}

	flushDone := make(chan error, 1)
	go func() { flushDone <- session.Flush(s.ctx) }()
	<-started
	s.Require().NoError(session.Edit("newer local text"))
	unblock()
	s.NoError(<-flushDone)
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for session.Snapshot().Note.Revision != 1 {
		select {
		case <-session.Changes():
		case <-deadline.C:
			s.FailNow("delayed save did not commit", "snapshot=%+v", session.Snapshot())
		}
	}
	snapshot := session.Snapshot()
	s.Equal(int64(1), snapshot.Note.Revision)
	s.Equal("newer local text", snapshot.Content)
	s.Equal("saving snapshot", snapshot.Note.Content)
	s.Equal(uint64(3), snapshot.Sequence)
	s.Equal(Dirty, snapshot.State)
	s.NoError(session.Flush(s.ctx))
	snapshot = session.Snapshot()
	s.Equal("newer local text", snapshot.Note.Content)
	s.Equal(int64(2), snapshot.Note.Revision)
}

func (s *editorSuite) TestPreparationRejectsInsertionAfterSourceChanges() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	preparation, err := session.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	s.Require().NoError(session.Edit("newer source"))
	s.ErrorIs(preparation.Complete("prepared source", nil), ErrPreparationStale)
	s.Equal("newer source", session.Snapshot().Content)
	preparation.Finish()
}

func (s *editorSuite) TestOldQuiesceResumeCannotReleaseNewerQuiesce() {
	oldResume, err := s.owner.Quiesce(s.ctx)
	s.Require().NoError(err)
	oldResume()
	newResume, err := s.owner.Quiesce(s.ctx)
	s.Require().NoError(err)
	oldResume()
	_, err = s.owner.Open(s.ctx, "")
	s.ErrorIs(err, ErrEditorPaused)
	newResume()
	_, err = s.owner.Open(s.ctx, "")
	s.NoError(err)
}

func (s *editorSuite) TestPreparationCapacityIsSharedAcrossSessions() {
	first, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	second, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	firstPreparation, err := first.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	secondPreparation, err := second.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	_, err = first.BeginPreparation(s.ctx)
	s.ErrorIs(err, media.ErrStagingFull)
	firstPreparation.Finish()
	secondPreparation.Finish()
}

func (s *editorSuite) TestExplicitSaveAndBlankDraftIsNotPersisted() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	for i := 0; i < 8; i++ {
		s.Require().NoError(session.Edit(fmt.Sprintf("typing %d", i)))
	}
	s.Require().NoError(session.EditTitle("Typing"))
	s.NoError(session.Flush(s.ctx))
	snapshot := session.Snapshot()
	s.Equal("typing 7", snapshot.Note.Content)
	s.Equal(int64(1), snapshot.Note.Revision)

	blank, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.ErrorIs(blank.Flush(s.ctx), ErrInvalidTitle)
	snapshot = blank.Snapshot()
	s.Empty(snapshot.Content)
	s.Equal("", snapshot.Note.Content)
	s.Equal(int64(0), snapshot.Note.Revision)
	_, err = s.store.Get(s.ctx, blank.Snapshot().Note.ID)
	s.ErrorIs(err, ErrNotFound)
}

func (s *editorSuite) TestInjectedSaveErrorsRetainEditsUntilExplicitRetry() {
	cases := []struct {
		name string
		err  error
	}{
		{name: "busy", err: errors.New("busy")},
		{name: "read-only", err: errors.New("read-only")},
		{name: "io", err: errors.New("io")},
		{name: "capacity", err: errors.New("capacity")},
	}
	originalSave := s.owner.save
	calls := make(map[string]int)
	failures := make(map[string]error)
	s.owner.save = func(ctx context.Context, note Note, pending []PendingAttachment) (Note, error) {
		calls[note.ID]++
		if calls[note.ID] == 1 {
			return Note{}, failures[note.ID]
		}
		return originalSave(ctx, note, pending)
	}
	for _, test := range cases {
		s.Run(test.name, func() {
			session, err := s.owner.Open(s.ctx, "")
			s.Require().NoError(err)
			failures[session.Snapshot().Note.ID] = test.err
			s.Require().NoError(session.EditTitle("Injected"))
			s.Require().NoError(session.Edit("initial source"))
			s.ErrorIs(session.Flush(s.ctx), test.err)
			failure := session.Snapshot()
			s.ErrorIs(failure.Err, test.err)
			s.Require().NoError(session.Edit("latest source"))
			s.Equal(1, calls[session.Snapshot().Note.ID])
			s.NoError(session.Flush(s.ctx))
			snapshot := session.Snapshot()
			s.Equal("latest source", snapshot.Content)
			s.Equal("latest source", snapshot.Note.Content)
			s.Equal(2, calls[session.Snapshot().Note.ID])
		})
	}
}

func (s *editorSuite) TestConflictPreservesLocalSourceAndRecoversAsDuplicate() {
	base, err := s.store.Save(s.ctx, Note{Title: "Base", Content: "base source"})
	s.Require().NoError(err)
	session, err := s.owner.Open(s.ctx, base.ID)
	s.Require().NoError(err)
	s.Require().NoError(session.Edit("local recovery source"))
	_, err = s.store.Save(s.ctx, Note{
		ID: base.ID, Title: "External", Content: "external source", Revision: base.Revision,
	})
	s.Require().NoError(err)
	s.Error(session.Flush(s.ctx))
	snapshot := session.Snapshot()
	s.Equal("local recovery source", snapshot.Content)
	s.Equal("base source", snapshot.Note.Content)
	s.Equal(int64(1), snapshot.Note.Revision)
	duplicate, err := session.RecoverDuplicate(s.ctx)
	s.Require().NoError(err)
	s.NotEqual(base.ID, duplicate.ID)
	s.Equal("local recovery source", duplicate.Content)
	s.Equal(int64(1), duplicate.Revision)
	current, err := s.store.Get(s.ctx, base.ID)
	s.Require().NoError(err)
	s.Equal("external source", current.Content)
	s.NoError(session.Close(s.ctx, true))
}

func (s *editorSuite) TestFailedCloseRetainsSessionUntilConfirmedDiscard() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Retained"))
	s.Require().NoError(session.Edit("retained source"))
	s.owner.save = func(context.Context, Note, []PendingAttachment) (Note, error) {
		return Note{}, errors.New("injected failure")
	}
	s.Error(session.Close(s.ctx, false))
	s.Equal("retained source", session.Snapshot().Content)
	s.False(session.closed)
	s.NoError(session.Close(s.ctx, true))
	s.ErrorIs(session.Flush(s.ctx), ErrEditorClosed)
}

func (s *editorSuite) TestHideAndQuiescePreserveDirtySession() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	id := session.Snapshot().Note.ID
	s.Require().NoError(session.EditTitle("Hidden"))
	s.Require().NoError(session.Edit("hidden source"))
	s.NoError(session.Hide(s.ctx))
	s.Require().NoError(session.Edit("new source before maintenance"))
	resume, err := s.owner.Quiesce(s.ctx)
	s.Require().NoError(err)
	snapshot := session.Snapshot()
	s.Equal("new source before maintenance", snapshot.Content)
	s.Equal("", snapshot.Note.Content)
	_, err = s.store.Get(s.ctx, id)
	s.ErrorIs(err, ErrNotFound)
	s.ErrorIs(session.Flush(s.ctx), ErrEditorPaused)
	s.ErrorIs(session.Edit("blocked"), ErrEditorPaused)
	_, err = s.owner.Open(s.ctx, id)
	s.ErrorIs(err, ErrEditorPaused)
	resume()
	s.NoError(session.Flush(s.ctx))
	reopened, err := s.owner.Open(s.ctx, id)
	s.Require().NoError(err)
	s.Same(session, reopened)
	s.Equal("new source before maintenance", reopened.Snapshot().Note.Content)
}

func (s *editorSuite) TestShutdownRejectsDirtySession() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Shutdown"))
	s.Require().NoError(session.Edit("safe shutdown source"))
	s.Error(s.owner.Shutdown(s.ctx))
	s.Equal(Dirty, session.Snapshot().State)
	s.Equal("", session.Snapshot().Note.Content)
	s.NoError(session.Close(s.ctx, true))
	s.NoError(s.owner.Shutdown(s.ctx))
	_, err = s.owner.Open(s.ctx, "")
	s.ErrorIs(err, ErrEditorClosed)
}

func (s *editorSuite) TestConcurrentEditorsShareRealDATAStore() {
	const editors = 8
	sessions := make([]*Session, editors)
	for i := range editors {
		session, err := s.owner.Open(s.ctx, "")
		s.Require().NoError(err)
		s.Require().NoError(session.EditTitle(fmt.Sprintf("Note %d", i)))
		s.Require().NoError(session.Edit(fmt.Sprintf("content %d", i)))
		sessions[i] = session
	}
	start := make(chan struct{})
	var group sync.WaitGroup
	results := make(chan error, editors)
	started := time.Now()
	for _, session := range sessions {
		group.Add(1)
		go func(session *Session) {
			defer group.Done()
			<-start
			results <- session.Flush(s.ctx)
		}(session)
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		s.NoError(err)
	}
	s.T().Logf("saved %d concurrent editor snapshots in %s", editors, time.Since(started))
	for i, session := range sessions {
		s.Equal(fmt.Sprintf("content %d", i), session.Snapshot().Note.Content)
		s.Equal(int64(1), session.Snapshot().Note.Revision)
	}
}

func (s *editorSuite) TestQuiesceCancelsAndJoinsPreparationBeforeReturn() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	preparation, err := session.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	go func() {
		<-preparation.Context.Done()
		preparation.Finish()
	}()
	resume, err := s.owner.Quiesce(s.ctx)
	s.Require().NoError(err)
	select {
	case <-preparation.done:
	default:
		s.FailNow("quiesce returned before preparation work was joined")
	}
	s.ErrorIs(preparation.Complete("late prepared source", nil), context.Canceled)
	resume()
}

func (s *editorSuite) TestUnchangedFlushPreservesCommittedTimestamp() {
	note, err := s.store.Save(s.ctx, Note{Title: "Committed", Content: "committed source"})
	s.Require().NoError(err)
	session, err := s.owner.Open(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Require().NoError(session.Edit("temporary source"))
	s.Require().NoError(session.Edit("committed source"))
	s.NoError(session.Flush(s.ctx))
	snapshot := session.Snapshot()
	s.Equal(note.Revision, snapshot.Note.Revision)
	s.Equal(note.UpdatedMS, snapshot.Note.UpdatedMS)
	s.Equal("committed source", snapshot.Content)
}

func (s *editorSuite) TestMaintenanceReadinessTracksSessionWorkAndQuiesceFlush() {
	s.True(s.owner.MaintenanceReady())
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	s.True(s.owner.MaintenanceReady())
	s.Require().NoError(session.EditTitle("Dirty"))
	s.Require().NoError(session.Edit("dirty content"))
	s.False(s.owner.MaintenanceReady())

	resume, err := s.owner.Quiesce(s.ctx)
	s.Require().NoError(err)
	s.False(s.owner.MaintenanceReady())
	s.Equal(Dirty, session.Snapshot().State)
	s.Equal("", session.Snapshot().Note.Content)
	resume()
	s.False(s.owner.MaintenanceReady())
	s.NoError(session.Flush(s.ctx))
	s.True(s.owner.MaintenanceReady())

	preparation, err := session.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	s.False(s.owner.MaintenanceReady())
	preparation.Finish()
	s.True(s.owner.MaintenanceReady())

	s.Require().NoError(session.Edit("save error"))
	s.owner.save = func(context.Context, Note, []PendingAttachment) (Note, error) {
		return Note{}, context.DeadlineExceeded
	}
	s.ErrorIs(session.Flush(s.ctx), context.DeadlineExceeded)
	s.False(s.owner.MaintenanceReady())
	s.owner.save = s.store.SaveWithAttachments
	s.NoError(session.Flush(s.ctx))
	s.True(s.owner.MaintenanceReady())
}

func (s *editorSuite) TestMaintenanceReadinessRejectsRunningSave() {
	session, err := s.owner.Open(s.ctx, "")
	s.Require().NoError(err)
	started := make(chan struct{})
	allowSave := make(chan struct{})
	originalSave := s.owner.save
	s.owner.save = func(ctx context.Context, note Note, pending []PendingAttachment) (Note, error) {
		close(started)
		<-allowSave
		return originalSave(ctx, note, pending)
	}
	s.Require().NoError(session.EditTitle("Running"))
	s.Require().NoError(session.Edit("save in progress"))
	flushDone := make(chan error, 1)
	go func() { flushDone <- session.Flush(s.ctx) }()
	<-started
	s.False(s.owner.MaintenanceReady())
	close(allowSave)
	s.NoError(<-flushDone)
	s.True(s.owner.MaintenanceReady())
}
