package datamaintenance

import (
	"context"
	"time"

	"runix/internal/notes"
)

func (s *coordinatorSuite) TestIdleDefersDirtyAndPreparingEditors() {
	s.garbage(1)
	session, err := s.notes.Editors().Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Idle"))
	s.Require().NoError(session.Edit("unsaved"))
	s.now = s.now.Add(idleDelay)
	ran, err := s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.False(ran)
	s.Require().NoError(session.Flush(s.ctx))
	preparation, err := session.BeginPreparation(s.ctx)
	s.Require().NoError(err)
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.False(ran)
	preparation.Finish()
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.True(ran)
	s.Equal(int64(0), s.snapshot().MediaCount)
}

func (s *coordinatorSuite) TestTimeBudgetStopsAtBatchBoundary() {
	s.garbage(100)
	s.now = s.now.Add(idleDelay)
	calls := 0
	s.coordinator.hooks.Ready = func() bool {
		calls++
		if calls == 3 {
			s.now = s.now.Add(cycleBudget)
		}
		return true
	}
	ran, err := s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.True(ran)
	s.True(s.coordinator.Status().Deferred)
	s.Equal(int64(36), s.snapshot().MediaCount)
}

func (s *coordinatorSuite) TestOffDuringCyclePreventsAnotherBatch() {
	s.garbage(100)
	s.now = s.now.Add(idleDelay)
	calls := 0
	s.coordinator.hooks.Ready = func() bool {
		calls++
		if calls == 3 {
			s.Require().NoError(s.coordinator.SetAutomatic(s.ctx, false))
		}
		return true
	}
	ran, err := s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.True(ran)
	s.True(s.coordinator.Status().Deferred)
	s.Equal(int64(36), s.snapshot().MediaCount)
	// Manual GC remains available when the automatic policy is Off.
	result, err := s.coordinator.Collect(s.ctx)
	s.NoError(err)
	s.Equal(36, result.Objects)
}

func (s *coordinatorSuite) TestCancelledWorkerReturnsWithoutStartingMaintenance() {
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.coordinator.Run(ctx, nil)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		s.FailNow("maintenance worker did not join after cancellation")
	}
	s.True(s.coordinator.Status().LastSuccess.IsZero())
	s.False(s.coordinator.Status().Pending)
}

func (s *coordinatorSuite) TestCompactionQuiesceFailureDoesNotLeaveEditorsPaused() {
	session, err := s.notes.Editors().Open(s.ctx, "")
	s.Require().NoError(err)
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	_, err = s.coordinator.Compact(ctx)
	s.ErrorIs(err, context.Canceled)
	s.NoError(session.EditTitle("Cancellation"))
	s.NoError(session.Edit("editor is available after cancellation"))
	s.NoError(session.Flush(s.ctx))
	s.Equal(notes.Clean, session.Snapshot().State)
}
