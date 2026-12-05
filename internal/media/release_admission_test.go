package media

import "context"

func (s *mediaSuite) TestCancelledBatchReleaseRetainsHoldsWhileAdmissionIsBusy() {
	hold, err := s.store.HoldNote(s.ctx, "cancelled-release-note")
	s.Require().NoError(err)
	runtime := s.data.MediaAdmission()
	runtime.NoteReleaseGate <- struct{}{}
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	releaseErr := s.store.ReleaseNoteHolds(ctx, hold)
	<-runtime.NoteReleaseGate
	s.ErrorIs(releaseErr, context.Canceled)
	runtime.Mu.Lock()
	count := runtime.NoteHolds["cancelled-release-note"]
	runtime.Mu.Unlock()
	s.Equal(1, count)
	s.Require().NoError(hold.Release())
	runtime.Mu.Lock()
	count = runtime.NoteHolds["cancelled-release-note"]
	runtime.Mu.Unlock()
	s.Zero(count)
}
