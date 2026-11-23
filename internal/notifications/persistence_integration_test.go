package notifications_test

import (
	"bytes"
	"context"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/usage"
)

type durableHistorySuite struct{ suite.Suite }

func TestDurableHistorySuite(t *testing.T) { suite.Run(t, new(durableHistorySuite)) }

func (s *durableHistorySuite) open(environment usage.Environment) (*notifications.Service, *usage.Store, func()) {
	ctx := context.Background()
	store, err := usage.Open(ctx, environment)
	s.Require().NoError(err)
	service := notifications.NewPersistent(store, nil)
	var once sync.Once
	closeSession := func() {
		once.Do(func() {
			s.NoError(service.Shutdown(ctx))
			s.NoError(store.Close(ctx))
		})
	}
	s.T().Cleanup(closeSession)
	s.Require().NoError(service.WaitLoaded(ctx))
	return service, store, closeSession
}

func (s *durableHistorySuite) TestRestartKeepsSafeFeedbackAndExistingState() {
	ctx := context.Background()
	environment := usage.Environment{StateHome: s.T().TempDir()}
	service, store, closeSession := s.open(environment)
	identity := launchable.Identity{ProviderID: "desktop", ItemID: "example.desktop"}
	geometry := usage.WindowGeometry{X: 10, Y: 20, Width: 640, Height: 420, Positioned: true}
	s.Require().NoError(store.Increment(ctx, usage.SuccessEvent{Identity: identity, UnixMS: 1234}))
	s.Require().NoError(store.SaveWindowGeometry(ctx, geometry))
	s.Require().NoError(store.SaveDefaultBrowser(ctx, "browser.desktop"))
	id, accepted := service.Create(notifications.Message{
		Source: "proxy", Severity: notifications.Error, Title: "Could not connect",
		Message: "Check your proxy settings.", Code: "connection-failed", Details: "Connection refused.",
		SessionDetails: "https://private.example/?token=secret password=private-password",
	})
	s.Require().True(accepted)
	service.MarkRead(id)
	_, accepted = service.Create(notifications.Message{
		Source: "storage", Severity: notifications.Warning, Title: "Session-only feedback",
		Message: "private-session-payload", Persistence: notifications.Session,
	})
	s.Require().True(accepted)
	_, accepted = service.Create(notifications.Message{
		Source: "calculator", Severity: notifications.Success, Title: "Copied",
		Message: "private-answer", Persistence: notifications.Ephemeral,
	})
	s.Require().True(accepted)
	closeSession()

	restored, reopened, _ := s.open(environment)
	entries := restored.Snapshot()
	s.Require().Len(entries, 1)
	s.Equal(id, entries[0].ID)
	s.Equal("Could not connect", entries[0].Title)
	s.Equal("Check your proxy settings.", entries[0].Message)
	s.Equal("Connection refused.", entries[0].Details)
	s.Equal("connection-failed", entries[0].Code)
	s.Empty(entries[0].SessionDetails)
	s.True(entries[0].Read)
	path, err := environment.Path()
	s.Require().NoError(err)
	database, err := os.ReadFile(path)
	s.Require().NoError(err)
	for _, secret := range []string{"token=secret", "private-password", "private-session-payload", "private-answer"} {
		s.False(bytes.Contains(database, []byte(secret)), "database contains %q", secret)
	}
	counts, err := reopened.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), counts[identity].Count)
	s.True(counts[identity].LastSuccess.Valid)
	s.Equal(int64(1234), counts[identity].LastSuccess.Int64)
	loadedGeometry, err := reopened.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&geometry, loadedGeometry)
	browser, err := reopened.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("browser.desktop", browser)
	newID, accepted := restored.Create(notifications.Message{Severity: notifications.Info, Title: "New event"})
	s.True(accepted)
	s.NotEqual(id, newID)
}

func (s *durableHistorySuite) TestClearDoesNotCancelOrReviveOperation() {
	environment := usage.Environment{StateHome: s.T().TempDir()}
	service, _, closeSession := s.open(environment)
	id, accepted := service.Create(notifications.Message{
		Source: "currency", Severity: notifications.Progress, Title: "Updating exchange rates",
	})
	s.Require().True(accepted)
	service.SetVisible(true)
	service.SetPresented(id)
	service.Clear()
	s.Empty(service.Snapshot())
	entry, exists := service.Get(id)
	s.Require().True(exists)
	s.Equal("Updating exchange rates", entry.Title)
	progress := 0.5
	s.True(service.Update(id, notifications.Message{
		Severity: notifications.Progress, Title: "Updating exchange rates", Progress: &progress,
	}))
	s.True(service.Complete(id, notifications.Message{
		Severity: notifications.Success, Title: "Exchange rates updated",
	}))
	closeSession()
	restored, _, _ := s.open(environment)
	s.Empty(restored.Snapshot())
}

func (s *durableHistorySuite) TestLiveIsolatedOperationIsNotInterruptedOrLocallyControlled() {
	environment := usage.Environment{StateHome: s.T().TempDir()}
	first, _, _ := s.open(environment)
	id, accepted := first.Create(notifications.Message{
		Source: "currency", Severity: notifications.Progress, Title: "Updating exchange rates",
	})
	s.Require().True(accepted)
	s.Require().NoError(first.Flush(context.Background()))
	second, _, _ := s.open(environment)
	entry, exists := second.Get(id)
	s.Require().True(exists)
	s.Equal(notifications.Progress, entry.Severity)
	s.True(entry.CompletedAt.IsZero())
	s.False(second.Complete(id, notifications.Message{Severity: notifications.Success, Title: "Incorrect owner"}))
	second.SetVisible(true)
	presentation, _ := second.Presentation()
	s.Empty(presentation)
	otherID, accepted := second.Create(notifications.Message{Severity: notifications.Info, Title: "Other instance"})
	s.True(accepted)
	s.NotEqual(id, otherID)
	s.True(first.Complete(id, notifications.Message{Severity: notifications.Success, Title: "Exchange rates updated"}))
}
