package notesview

import (
	"context"
	"runtime"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/notes"
	markdownview "runix/internal/ui/markdown"
)

type replacementSuite struct{ suite.Suite }

func TestReplacementSuite(t *testing.T) { suite.Run(t, new(replacementSuite)) }

func (s *replacementSuite) TestStaleReplacementKeepsCurrentEditorAndSource() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"notes-replacement-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	s.Require().NoError(markdownview.Install(engine))
	a, err := Install(engine, store, nil, nil, nil, nil, nil)
	s.Require().NoError(err)
	defer func() {
		s.NoError(store.Editors().Shutdown(ctx))
		a.Stop()
		a.Delete()
		engine.Delete()
		s.NoError(data.Close(ctx))
	}()

	session, err := store.Editors().Open(ctx, "")
	s.Require().NoError(err)
	defer func() { s.NoError(session.Close(ctx, true)) }()
	s.Require().NoError(session.Edit("before"))
	a.current = session
	a.currentID = session.Snapshot().Note.ID
	a.sessions[session] = struct{}{}
	a.state.Source = "before"
	a.replacement = &replacement{
		session: session, sequence: session.Snapshot().Sequence, source: a.state.Source, approved: true,
	}
	s.Require().NoError(session.Edit("changed while replacement was pending"))
	a.state.Source = "changed while replacement was pending"

	s.False(a.CommitReplacement())
	s.Same(session, a.current)
	s.Equal("changed while replacement was pending", session.Snapshot().Content)
	s.Equal("changed while replacement was pending", a.state.Source)
	a.replacement = &replacement{
		session: session, sequence: session.Snapshot().Sequence, source: a.state.Source, approved: true,
	}
	a.state.Source = "oversized source not accepted by Session.Edit"
	s.False(a.CommitReplacement())
	s.Same(session, a.current)
	s.Equal("oversized source not accepted by Session.Edit", a.state.Source)
}

func (s *replacementSuite) TestCommittedSamePreparedSessionRemainsCurrent() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"notes-replacement-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	s.Require().NoError(markdownview.Install(engine))
	a, err := Install(engine, store, nil, nil, nil, nil, nil)
	s.Require().NoError(err)
	defer func() {
		s.NoError(store.Editors().Shutdown(ctx))
		a.Stop()
		a.Delete()
		engine.Delete()
		s.NoError(data.Close(ctx))
	}()

	session, err := store.Editors().Open(ctx, "")
	s.Require().NoError(err)
	defer func() { s.NoError(session.Close(ctx, true)) }()
	s.Require().NoError(session.Edit("kept source"))
	a.current = session
	a.currentID = session.Snapshot().Note.ID
	a.sessions[session] = struct{}{}
	destination := "note:" + session.Snapshot().Note.ID
	a.prepared = &prepared{destination: destination, session: session}
	a.state.Source = "kept source"
	a.replacement = &replacement{
		session: session, sequence: session.Snapshot().Sequence, source: a.state.Source, approved: true,
	}
	a.state.Source = "stale source"

	s.False(a.CommitReplacement())
	s.Same(session, a.current)
	a.state.Source = "kept source"
	a.replacement = &replacement{
		session: session, sequence: session.Snapshot().Sequence, source: a.state.Source, approved: true,
	}
	s.True(a.CommitReplacement())
	s.Same(session, a.current)
	s.Equal("kept source", session.Snapshot().Content)
	s.True(a.CommitNavigation(destination))
	s.Same(session, a.current)
	s.Equal("kept source", a.state.Source)
}

func (s *replacementSuite) TestSuccessfulFlushRetiresEditorAfterPersistingSource() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"notes-replacement-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	s.Require().NoError(markdownview.Install(engine))
	a, err := Install(engine, store, nil, nil, nil, nil, nil)
	s.Require().NoError(err)
	defer func() {
		s.NoError(store.Editors().Shutdown(ctx))
		a.Stop()
		a.Delete()
		engine.Delete()
		s.NoError(data.Close(ctx))
	}()

	session, err := store.Editors().Open(ctx, "")
	s.Require().NoError(err)
	deadline := time.Now().Add(3 * time.Second)
	for a.state.RetentionBusy && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.Require().False(a.state.RetentionBusy, "initial Notes state did not settle")
	s.Require().NoError(session.EditTitle("Retirement"))
	s.Require().NoError(session.Edit("persist before retirement"))
	s.Require().NoError(session.Flush(ctx))
	a.current = session
	a.currentID = session.Snapshot().Note.ID
	a.sessions[session] = struct{}{}
	a.state.Source = session.Snapshot().Content
	var accepted bool
	finished := false
	a.GuardReplacement(nil, func(ok bool) { accepted, finished = ok, true })
	guardDeadline := time.Now().Add(3 * time.Second)
	for !finished && time.Now().Before(guardDeadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.Require().True(finished, "replacement guard did not settle")
	s.True(accepted)
	s.True(a.CommitReplacement())
	a.workers.Wait()
	s.Nil(a.current)
	s.Equal("persist before retirement", session.Snapshot().Content)
	reopened, err := store.Editors().Open(ctx, session.Snapshot().Note.ID)
	s.Require().NoError(err)
	s.NotSame(session, reopened)
	s.NoError(reopened.Close(ctx, true))
	stored, err := store.Get(ctx, session.Snapshot().Note.ID)
	s.Require().NoError(err)
	s.Equal("persist before retirement", stored.Content)
}

func (s *replacementSuite) TestRejectedPreparedSessionIsRetired() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"notes-replacement-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	s.Require().NoError(markdownview.Install(engine))
	a, err := Install(engine, store, nil, nil, nil, nil, nil)
	s.Require().NoError(err)
	defer func() {
		s.NoError(store.Editors().Shutdown(ctx))
		a.Stop()
		a.Delete()
		engine.Delete()
		s.NoError(data.Close(ctx))
	}()
	session, err := store.Editors().Open(ctx, "")
	s.Require().NoError(err)
	destination := "note:" + session.Snapshot().Note.ID
	a.sessions[session] = struct{}{}
	a.prepared = &prepared{destination: destination, session: session}
	s.False(a.CommitNavigation("stale destination"))
	a.CancelPrepared("stale destination")
	s.NotNil(a.prepared)
	a.CancelPrepared(destination)
	a.workers.Wait()
	s.Nil(a.prepared)
	_, err = store.Get(ctx, session.Snapshot().Note.ID)
	s.ErrorIs(err, notes.ErrNotFound)
	s.ErrorIs(session.Edit("closed input"), notes.ErrEditorClosed)
}
