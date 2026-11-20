package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type desktopSuite struct{ suite.Suite }

func TestDesktopSuite(t *testing.T) { suite.Run(t, new(desktopSuite)) }

func (s *desktopSuite) event(service *Service) DesktopEvent {
	s.T().Helper()
	select {
	case event := <-service.DesktopEvents():
		return event
	default:
		s.FailNow("missing desktop publication")
		return DesktopEvent{}
	}
}

func (s *desktopSuite) quiet(service *Service) {
	s.T().Helper()
	select {
	case event := <-service.DesktopEvents():
		s.FailNow("unexpected desktop publication", "%+v", event)
	default:
	}
}

func (s *desktopSuite) TestCapturedVisibilityWithoutReadOrBudgetConsumption() {
	service := New()
	id, accepted := service.Create(Message{Severity: Error, Title: "Could not save"})
	s.Require().True(accepted)
	event := s.event(service)
	service.SetVisible(true)
	entry, available := service.DesktopEntry(event)
	s.Require().True(available, "publication captured hidden state")
	s.Equal(id, entry.ID)
	s.False(entry.Read)
	service.SetVisible(false)
	service.Advance(time.Hour)
	entry, available = service.DesktopEntry(event)
	s.Require().True(available)
	s.False(entry.Read)
	s.Len(service.Query(Filter{}), 1)
	service.SetVisible(true)
	service.SetPresented(id)
	service.Advance(9 * time.Second)
	presented, _ := service.Presentation()
	s.Require().Len(presented, 1, "desktop delivery must not consume visible time")
	s.Equal(id, presented[0].ID)
	service.SetVisible(false)
	s.quiet(service)
}

func (s *desktopSuite) TestVisibleAndRoutineEventsStayInternal() {
	service := New()
	service.SetVisible(true)
	for _, severity := range []Severity{Warning, Error, Info, Success, Progress} {
		_, accepted := service.Create(Message{Severity: severity, Background: true})
		s.Require().True(accepted)
	}
	service.SetVisible(false)
	s.quiet(service)
	for _, severity := range []Severity{Info, Success, Progress} {
		_, accepted := service.Create(Message{Severity: severity})
		s.Require().True(accepted)
	}
	s.quiet(service)
	for _, severity := range []Severity{Info, Success} {
		_, accepted := service.Create(Message{Severity: severity, Background: true})
		s.Require().True(accepted)
		entry, available := service.DesktopEntry(s.event(service))
		s.Require().True(available)
		s.Equal(severity, entry.Severity)
	}
	options := DefaultOptions()
	options.Desktop = false
	disabled := NewWithOptions(options)
	_, accepted := disabled.Create(Message{Severity: Error, Background: true})
	s.True(accepted)
	s.quiet(disabled)
	s.Len(disabled.Query(Filter{Unread: true}), 1)
}

func (s *desktopSuite) TestGroupedPublicationReplacesAndInvalidatesPendingDelivery() {
	service := New()
	message := Message{Severity: Warning, Source: "fixture", Group: "save", Title: "Could not save"}
	id, _ := service.Create(message)
	stale := s.event(service)
	message.Message = "Try again."
	repeated, _ := service.Create(message)
	s.Equal(id, repeated)
	_, available := service.DesktopEntry(stale)
	s.False(available)
	service.Create(message)
	latest := s.event(service)
	s.quiet(service)
	entry, available := service.DesktopEntry(latest)
	s.Require().True(available)
	s.Equal(uint64(3), entry.Count)
	s.Equal("Try again.", entry.Message)
	s.Len(service.Query(Filter{}), 1)
	service.SetVisible(true)
	service.Create(message)
	_, available = service.DesktopEntry(latest)
	s.False(available, "a visible replacement must invalidate older hidden work")
	s.quiet(service)
}

func (s *desktopSuite) TestProgressCompletionUsesSameRecordAndCompletionVisibility() {
	service := New()
	service.SetVisible(true)
	id, _ := service.Create(Message{Severity: Progress, Title: "Working"})
	service.SetVisible(false)
	s.True(service.Update(id, Message{Severity: Progress, Title: "Downloading"}))
	s.quiet(service)
	s.True(service.Complete(id, Message{Severity: Error, Title: "Could not download"}))
	entry, available := service.DesktopEntry(s.event(service))
	s.Require().True(available)
	s.Equal(id, entry.ID)
	s.Equal(Error, entry.Severity)
	s.Equal(uint64(1), entry.Count)
	s.False(entry.Read)
	s.Len(service.Query(Filter{}), 1)
	id, _ = service.Create(Message{Severity: Progress, Title: "Working"})
	service.SetVisible(true)
	s.True(service.Complete(id, Message{Severity: Warning, Title: "Partly done"}))
	s.quiet(service)
}

func (s *desktopSuite) TestBoundedBurstRetainsHistoryAndRejectsDeletedOrClosedEntries() {
	service := New()
	for range 100 {
		_, accepted := service.Create(Message{Severity: Error, Title: "Could not save"})
		s.Require().True(accepted)
	}
	s.Len(service.Query(Filter{}), 100)
	s.Len(service.desktopEvents, desktopQueueLimit)
	var latest DesktopEvent
	for range desktopQueueLimit {
		latest = s.event(service)
	}
	s.Equal(uint64(100), latest.ID)
	service.Delete(latest.ID)
	_, available := service.DesktopEntry(latest)
	s.False(available)
	service.Create(Message{Severity: Warning})
	latest = s.event(service)
	service.Close()
	_, available = service.DesktopEntry(latest)
	s.False(available)
}
