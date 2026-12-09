package notifications

import (
	"encoding/json"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type serviceSuite struct{ suite.Suite }

func TestServiceSuite(t *testing.T) { suite.Run(t, new(serviceSuite)) }

func (s *serviceSuite) TestActionRevisionOwnerLifecycleAndCancelAcknowledgement() {
	service := New()
	id, ok := service.Create(Message{Severity: Progress, Title: "Working"})
	s.Require().True(ok)
	action := Action{ID: "cancel", Label: "Cancel", Kind: "cancel", Enabled: true}
	dispatched := 0
	s.True(service.RegisterActionOwner(id, []Action{action}, func(string) bool { dispatched++; return true }))
	entry, ok := service.Get(id)
	s.Require().True(ok)
	request := ActionRequest{ID: id, Revision: entry.ActionRevision, ActionID: "cancel"}
	result, ok := service.DispatchAction(request)
	s.Require().True(ok)
	s.Equal(action.ID, result.ID)
	s.True(result.Busy)
	s.Equal(1, dispatched)
	current, _ := service.Get(id)
	s.Equal(Progress, current.Severity, "accepted cancel request must not complete the operation")
	s.True(current.Actions[0].Busy)
	s.False(dispatchAccepted(service, ActionRequest{ID: id, Revision: current.ActionRevision, ActionID: "cancel"}))
	s.False(dispatchAccepted(service, request))
	s.True(service.Complete(id, Message{Severity: Success, Title: "Done"}))
	s.False(dispatchAccepted(service, ActionRequest{ID: id, Revision: current.ActionRevision, ActionID: "cancel"}))
}

func (s *serviceSuite) TestActionOwnerDisappearanceAndSafeSettings() {
	service := New()
	id, ok := service.Create(Message{Severity: Progress, Title: "Working", Actions: []Action{
		{ID: "settings", Label: "Settings", Kind: "settings", Section: "appearance", Enabled: true},
		{ID: "bad", Label: "Bad", Kind: "settings", Section: "file:///etc/passwd", Enabled: true},
	}})
	s.Require().True(ok)
	entry, _ := service.Get(id)
	settingsRequest := ActionRequest{ID: id, Revision: entry.ActionRevision, ActionID: "settings"}
	settingsAction, accepted := service.DispatchAction(settingsRequest)
	s.True(accepted)
	s.Equal("appearance", settingsAction.Section)
	s.False(dispatchAccepted(service, settingsRequest))
	action := Action{ID: "retry", Label: "Retry", Kind: "retry", Enabled: true}
	s.True(service.RegisterActionOwner(id, []Action{action}, func(string) bool { return true }))
	entry, _ = service.Get(id)
	request := ActionRequest{ID: id, Revision: entry.ActionRevision, ActionID: "retry"}
	s.True(service.ValidateAction(id, request.Revision))
	service.UnregisterActionOwner(id)
	s.False(service.ValidateAction(id, request.Revision))
	s.False(dispatchAccepted(service, request))
	current, _ := service.Get(id)
	s.Len(current.Actions, 1)
	s.Equal("appearance", current.Actions[0].Section)
	_, eligible := current.PersistentProjection()
	s.True(eligible)
}

func (s *serviceSuite) TestDurableReviewRouteIsWhitelistedAndRestored() {
	service := New()
	id, ok := service.Create(Message{Severity: Warning, Title: "Shortcuts need attention", Actions: []Action{
		{ID: "review", Label: "Review shortcuts", Kind: "route", Section: "hotkey-recovery", Enabled: true},
		{ID: "foreign", Label: "Foreign route", Kind: "route", Section: "file:///etc/passwd", Enabled: true},
	}})
	s.Require().True(ok)
	entry, found := service.Get(id)
	s.Require().True(found)
	projection, eligible := entry.PersistentProjection()
	s.Require().True(eligible)
	s.Equal([]Action{
		{ID: "review", Label: "Review shortcuts", Kind: "route", Section: "hotkey-recovery", Enabled: true},
	}, projection.Actions)
	request := ActionRequest{ID: id, Revision: entry.ActionRevision, ActionID: "review"}
	action, accepted := service.DispatchAction(request)
	s.True(accepted)
	s.Equal("hotkey-recovery", action.Section)
}

func dispatchAccepted(service *Service, request ActionRequest) bool {
	_, accepted := service.DispatchAction(request)
	return accepted
}

func (s *serviceSuite) TestActionRevisionSurvivesNumericProgressOnly() {
	service := New()
	id, ok := service.Create(Message{Severity: Progress, Title: "Working", Progress: new(0.1)})
	s.Require().True(ok)
	action := Action{ID: "retry", Label: "Retry", Kind: "retry", Enabled: true}
	calls := 0
	s.True(service.RegisterActionOwner(id, []Action{action}, func(string) bool { calls++; return true }))
	entry, _ := service.Get(id)
	request := ActionRequest{ID: id, Revision: entry.ActionRevision, ActionID: action.ID}
	s.True(service.Update(id, Message{Severity: Progress, Title: "Working", Progress: new(0.9)}))
	progress, _ := service.Get(id)
	s.Equal(request.Revision, progress.ActionRevision)
	s.True(service.Update(id, Message{Severity: Progress, Title: "Changed", Progress: new(1.0)}))
	changed, _ := service.Get(id)
	s.NotEqual(request.Revision, changed.ActionRevision)
	_, ok = service.DispatchAction(request)
	s.False(ok)
	s.Zero(calls)
}

func (s *serviceSuite) TestActionDescriptorsAreClonedByPublicReads() {
	service := New()
	service.SetVisible(true)
	id, ok := service.Create(Message{Severity: Info, Actions: []Action{
		{ID: "settings", Label: "Settings", Kind: "settings", Section: "general", Enabled: true},
	}})
	s.Require().True(ok)
	entry, ok := service.Get(id)
	s.Require().True(ok)
	entry.Actions[0].ID = "changed"
	detail, _, _ := service.Detail(id)
	detail.Actions[0].ID = "changed"
	snapshot := service.Snapshot()
	snapshot[0].Actions[0].ID = "changed"
	presentation, _ := service.Presentation()
	presentation[0].Actions[0].ID = "changed"
	current, _ := service.Get(id)
	s.Equal("settings", current.Actions[0].ID)
}

func (s *serviceSuite) TestConcurrentDeduplicationAndLifecycle() {
	service := New()
	service.SetVisible(true)
	const workers = 80
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			service.Create(Message{Source: "test", Severity: Warning, Message: "event", Group: "shared"})
		}()
	}
	wg.Wait()
	entries := service.Snapshot()
	s.Len(entries, 1)
	s.Equal(uint64(workers), entries[0].Count)
	s.False(entries[0].Read)
	s.False(entries[0].CompletedAt.IsZero())
	id := entries[0].ID
	s.False(service.Update(id, Message{Severity: Progress}))
	s.False(service.Complete(id, Message{Severity: Success, Message: "done"}))
}

func (s *serviceSuite) TestPresentationAcknowledgementAndDuration() {
	now := time.Now()
	opts := DefaultOptions()
	opts.Now = func() time.Time { return now }
	opts.InfoDuration = 4 * time.Second
	service := NewWithOptions(opts)
	id, _ := service.Create(Message{Severity: Info, Message: "info"})
	service.SetVisible(true)
	entries, _ := service.Presentation()
	s.Len(entries, 1)
	service.Advance(5 * time.Second)
	entries, _ = service.Presentation()
	s.Len(entries, 1)
	service.SetPresented(id)
	service.Advance(3 * time.Second)
	entries, _ = service.Presentation()
	s.Len(entries, 1)
	service.Advance(time.Second)
	entries, _ = service.Presentation()
	s.Empty(entries)
	s.Len(service.Snapshot(), 1)
}

func (s *serviceSuite) TestPreemptionAndHistoryProjection() {
	service := New()
	service.SetVisible(true)
	low, _ := service.Create(Message{Source: "ui", Severity: Info, Message: "routine"})
	high, _ := service.Create(Message{Source: "net", Severity: Error, Message: "failure", Details: "safe"})
	entries, _ := service.Presentation()
	s.Len(entries, 1)
	s.Equal(high, entries[0].ID)
	service.SetPresented(high)
	service.Dismiss(high)
	entries, _ = service.Presentation()
	s.Len(entries, 1)
	s.Equal(low, entries[0].ID)
	entry, _ := service.Get(high)
	_, ok := entry.PersistentProjection()
	s.True(ok)
	s.Empty(entry.SessionDetails)
}

func (s *serviceSuite) TestScopeEphemeralAndClosed() {
	service := New()
	service.SetVisible(true)
	id, _ := service.Create(Message{Severity: Progress, Persistence: Ephemeral, Scope: "screen"})
	s.Empty(service.Snapshot())
	s.True(service.Update(id, Message{Severity: Progress}))
	service.EndScope("screen")
	_, ok := service.Get(id)
	s.True(ok)
	s.True(service.Complete(id, Message{Severity: Success, Message: "done"}))
	_, ok = service.Get(id)
	s.False(ok)
	service.EndScope("")
	service.Close()
	_, ok = service.Create(Message{Severity: Info})
	s.False(ok)
}

func (s *serviceSuite) TestTerminalCreateDeduplicatesAndProgressRequiresExplicitID() {
	service := New()
	service.SetVisible(true)
	first, ok := service.Create(Message{Source: "network", Group: "offline", Severity: Warning, Message: "offline"})
	s.True(ok)
	second, ok := service.Create(Message{
		Source: "network", Group: "offline", Severity: Error, Message: "still offline",
	})
	s.True(ok)
	s.Equal(first, second)
	entry, ok := service.Get(first)
	s.True(ok)
	s.Equal(uint64(2), entry.Count)
	s.Equal(Error, entry.Severity)
	s.False(entry.Read)
	s.NotZero(entry.CompletedAt)
	third, ok := service.Create(Message{Source: "network", Group: "offline", Severity: Progress})
	s.True(ok)
	s.NotEqual(first, third)
}

func (s *serviceSuite) TestUpdatePreservesIdentityAndProjectionPrivacy() {
	service := New()
	progress := 0.25
	id, ok := service.Create(Message{
		Source: "job", Group: "download", Severity: Progress, Persistence: Persistent, Scope: "screen",
		Progress: &progress, SessionDetails: "private",
	})
	s.True(ok)
	s.False(service.Update(id, Message{Severity: Warning}))
	updated := 0.75
	s.True(service.Update(id, Message{
		Source: "changed", Group: "changed", Severity: Progress, Persistence: Session, Scope: "other",
		Progress: &updated, SessionDetails: "private",
	}))
	entry, ok := service.Get(id)
	s.True(ok)
	s.Equal("job", entry.Source)
	s.Equal("download", entry.Group)
	s.Equal(Persistent, entry.Persistence)
	s.Equal("screen", entry.Scope)
	s.Equal(uint64(1), entry.Count)
	*entry.Progress = 0
	copy, _ := service.Get(id)
	s.Equal(0.75, *copy.Progress)
	projection, ok := copy.PersistentProjection()
	s.True(ok)
	s.Equal(0.75, *projection.Progress)
	encoded, err := json.Marshal(projection)
	s.Require().NoError(err)
	s.NotContains(string(encoded), "private")
	s.NotContains(string(encoded), "session_details")
	session, _ := service.Create(Message{Severity: Info, Persistence: Session})
	transient, _ := service.Get(session)
	_, eligible := transient.PersistentProjection()
	s.False(eligible)
}

func (s *serviceSuite) TestQueueOverflowRetainsImportantHistoryAndExpiresOldRoutine() {
	now := time.Now()
	opts := DefaultOptions()
	opts.Now = func() time.Time { return now }
	opts.QueueLimit = 2
	service := NewWithOptions(opts)
	routine1, _ := service.Create(Message{Severity: Info, Message: "old routine"})
	routine2, _ := service.Create(Message{Severity: Success, Message: "routine"})
	errorID, _ := service.Create(Message{Severity: Error, Message: "important"})
	entries, queued := service.Presentation()
	s.Empty(entries)
	s.Equal(2, queued)
	s.Equal(uint64(1), service.Suppressed())
	snapshot := service.Snapshot()
	s.Len(snapshot, 3)
	s.Equal(routine2, snapshot[1].ID)
	s.Equal(errorID, snapshot[2].ID)
	now = now.Add(31 * time.Second)
	service.Advance(time.Second)
	_, queued = service.Presentation()
	s.Equal(1, queued)
	_, ok := service.Get(routine1)
	s.True(ok)
}

func (s *serviceSuite) TestDismissedEphemeralOperationCompletesWithoutResurrection() {
	service := New()
	service.SetVisible(true)
	id, _ := service.Create(Message{Severity: Progress, Persistence: Ephemeral})
	service.Dismiss(id)
	_, ok := service.Get(id)
	s.True(ok)
	s.True(service.Complete(id, Message{Severity: Success}))
	_, ok = service.Get(id)
	s.False(ok)
}

func (s *serviceSuite) TestPreemptionResumesRemainingAcknowledgedTime() {
	now := time.Now()
	opts := DefaultOptions()
	opts.Now = func() time.Time { return now }
	service := NewWithOptions(opts)
	service.SetVisible(true)
	low, _ := service.Create(Message{Severity: Info, Message: "routine"})
	service.SetPresented(low)
	service.Advance(2 * time.Second)
	high, _ := service.Create(Message{Severity: Error, Message: "failure"})
	entries, _ := service.Presentation()
	s.Equal(high, entries[0].ID)
	service.SetPresented(high)
	service.Advance(10 * time.Second)
	entries, _ = service.Presentation()
	s.Equal(low, entries[0].ID)
	service.SetPresented(low)
	service.Advance(time.Second)
	entries, _ = service.Presentation()
	s.Len(entries, 1)
	service.Advance(time.Second)
	entries, _ = service.Presentation()
	s.Empty(entries)
}

func (s *serviceSuite) TestCompletionStartsTerminalDurationAndRejectsBadTransitions() {
	service := New()
	service.SetVisible(true)
	id, _ := service.Create(Message{Source: "worker", Severity: Progress})
	service.SetPresented(id)
	s.False(service.Complete(id, Message{Severity: Progress}))
	s.True(service.Complete(id, Message{Source: "changed", Severity: Success, Message: "done"}))
	entry, ok := service.Get(id)
	s.True(ok)
	s.Equal("worker", entry.Source)
	s.Equal(Success, entry.Severity)
	s.NotZero(entry.CompletedAt)
	service.Advance(2 * time.Second)
	entries, _ := service.Presentation()
	s.Len(entries, 1)
	service.Advance(time.Second)
	entries, _ = service.Presentation()
	s.Empty(entries)
}

func (s *serviceSuite) TestPauseAndAcknowledgementDoNotConsumeHiddenTime() {
	service := New()
	service.SetVisible(true)
	id, _ := service.Create(Message{Severity: Info})
	service.SetPresented(id)
	service.Advance(time.Second)
	service.SetReading(id, true)
	service.Advance(time.Hour)
	service.SetReading(id, false)
	service.SetVisible(false)
	service.Advance(time.Hour)
	service.SetVisible(true)
	service.Advance(time.Hour)
	service.SetPresented(id)
	service.SetPresented(0)
	service.Advance(time.Hour)
	entries, _ := service.Presentation()
	s.Require().Len(entries, 1)
	s.Equal(id, entries[0].ID)
	service.SetPresented(id)
	service.Advance(3 * time.Second)
	entries, _ = service.Presentation()
	s.Empty(entries)
}

func (s *serviceSuite) TestGroupingReadAndScopeAreIndependentOfHistory() {
	service := New()
	service.SetVisible(true)
	message := Message{Source: "browser", Group: "save", Severity: Warning, Scope: "form-1"}
	id, _ := service.Create(message)
	service.MarkRead(id)
	service.Create(message)
	entry, _ := service.Get(id)
	s.False(entry.Read)
	s.Equal(uint64(2), entry.Count)
	other, _ := service.Create(Message{Source: "proxy", Group: "save", Severity: Warning})
	s.NotEqual(id, other)
	service.EndScope("")
	entries, _ := service.Presentation()
	s.Require().Len(entries, 1)
	s.Equal(id, entries[0].ID)
	service.EndScope("form-1")
	entries, _ = service.Presentation()
	s.Require().Len(entries, 1)
	s.Equal(other, entries[0].ID)
	s.Len(service.Snapshot(), 2)
	service.Dismiss(other)
	entry, _ = service.Get(other)
	s.False(entry.Read)
	newID, _ := service.Create(Message{Source: "proxy", Group: "save", Severity: Warning})
	s.NotEqual(other, newID)
}

func (s *serviceSuite) TestSaturatedImportantQueueKeepsOperationsAndHistory() {
	opts := DefaultOptions()
	opts.QueueLimit = 2
	service := NewWithOptions(opts)
	first, _ := service.Create(Message{Severity: Warning})
	second, _ := service.Create(Message{Severity: Error})
	op, _ := service.Create(Message{Severity: Progress, Persistence: Ephemeral})
	s.Equal(uint64(1), service.Suppressed())
	s.Len(service.Snapshot(), 2)
	s.True(service.Update(op, Message{Severity: Progress}))
	service.SetVisible(true)
	entries, queued := service.Presentation()
	s.Require().Len(entries, 1)
	s.Equal(second, entries[0].ID)
	s.Equal(1, queued)
	service.Dismiss(second)
	entries, _ = service.Presentation()
	s.Require().Len(entries, 1)
	s.Equal(first, entries[0].ID)
	s.True(service.Complete(op, Message{Severity: Info}))
	_, exists := service.Get(op)
	s.False(exists)
}

func (s *serviceSuite) TestRetentionUsesCompletionAndDoesNotEndPresentation() {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	opts := DefaultOptions()
	opts.Now = func() time.Time { return now }
	opts.HistoryLimit = 1
	opts.HistoryAge = time.Hour
	service := NewWithOptions(opts)
	op, _ := service.Create(Message{Severity: Progress})
	old, _ := service.Create(Message{Severity: Error})
	service.SetVisible(true)
	now = now.Add(time.Minute)
	newID, _ := service.Create(Message{Severity: Warning})
	history := service.Snapshot()
	s.Require().Len(history, 2)
	s.Equal(op, history[0].ID)
	s.Equal(newID, history[1].ID)
	shown, _ := service.Presentation()
	s.Require().Len(shown, 1)
	s.Equal(old, shown[0].ID, "history retention does not end a selected toast")
	service.Dismiss(old)
	_, exists := service.Get(old)
	s.False(exists)
	now = now.Add(2 * time.Hour)
	service.Advance(time.Second)
	s.True(service.Complete(op, Message{Severity: Info}))
	history = service.Snapshot()
	s.Require().Len(history, 1)
	s.Equal(op, history[0].ID, "an old operation is retained from its completion time")
}

func (s *serviceSuite) TestInvalidAndStaleUpdatesCannotResurrectOperations() {
	service := New()
	invalid := math.NaN()
	_, accepted := service.Create(Message{Severity: Progress, Progress: &invalid})
	s.False(accepted)
	id, _ := service.Create(Message{Severity: Progress})
	s.False(service.Update(id, Message{Severity: Progress, Progress: &invalid}))
	s.False(service.Update(id+1, Message{Severity: Progress}))
	s.True(service.Complete(id, Message{Severity: Info}))
	s.False(service.Update(id, Message{Severity: Progress}))
	s.False(service.Complete(id, Message{Severity: Error}))
	id, _ = service.Create(Message{Severity: Progress})
	service.Close()
	s.False(service.Update(id, Message{Severity: Progress}))
	s.False(service.Complete(id, Message{Severity: Info}))
}
