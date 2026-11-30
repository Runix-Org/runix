package translation

import (
	"os"
	"strings"
	"testing"
	"time"

	"runix/internal/confirmation"
	"runix/internal/networksettings"
	"runix/internal/preferences"
)

func (s *bingAdapterSuite) TestLiveAuthorizedService() {
	if os.Getenv("RUNIX_TRANSLATION_LIVE") != "microsoft" {
		s.T().Skip("set RUNIX_TRANSLATION_LIVE=microsoft to send synthetic Bing translations")
	}
	store := preferences.New(s.T().TempDir())
	manager, err := networksettings.New(store)
	s.Require().NoError(err)
	defer manager.Close()
	service, err := NewService(store, manager)
	s.Require().NoError(err)
	defer service.Close()
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	consent, err := service.RequireConsent(intent, []string{"microsoft"}, false)
	s.Require().NoError(err)
	_, err = service.Resolve(consent, confirmation.Confirmed)
	s.Require().NoError(err)
	for _, sample := range []struct {
		source, target, detected, text, word string
	}{
		{"en", "ru", "en", "Please save the document.", "документ"},
		{"ru", "en", "ru", "Пожалуйста, сохрани документ.", "document"},
		{"auto", "ru", "en", "Please save the document.", "документ"},
		{"auto", "en", "ru", "Пожалуйста, сохрани документ.", "document"},
	} {
		started := time.Now()
		result, translateErr := service.Translate(intent, Request{
			Provider: "microsoft", Source: sample.source, Target: sample.target, Text: sample.text,
		})
		s.Require().NoError(translateErr, "stop on the first failed live operation")
		s.Require().Equal("microsoft", result.Provider)
		s.Require().Equal(sample.detected, result.Source)
		s.Require().Equal(sample.target, result.Target)
		s.Require().Contains(strings.ToLower(result.Text), sample.word)
		s.Require().False(result.SameLanguage || result.UnknownSource || result.UnchangedWarning)
		s.T().Logf("source=%s target=%s detected=%s translated=%q latency=%s",
			sample.source, sample.target, result.Source, result.Text, time.Since(started))
	}
}

func (s *bingAdapterSuite) TestLiveSessionComparison() {
	if os.Getenv("RUNIX_TRANSLATION_COMPARISON_LIVE") != "yandex-microsoft" {
		s.T().Skip("set RUNIX_TRANSLATION_COMPARISON_LIVE=yandex-microsoft to send one synthetic comparison")
	}
	store := preferences.New(s.T().TempDir())
	manager, err := networksettings.New(store)
	s.Require().NoError(err)
	service, err := NewService(store, manager)
	s.Require().NoError(err)
	session := NewSession(service)
	s.T().Cleanup(func() {
		session.Close()
		service.Close()
		manager.Close()
	})
	snapshot := service.Snapshot()
	s.Require().NoError(service.SetProviderEnabled(snapshot.Revision, "microsoft", true, ""))
	session.Open("Please save this document.")
	choices := session.View().Choices
	choices.Source, choices.Target = "en", "ru"
	session.Choose(choices)
	view := session.View()
	consentReply := <-session.BeginConsent(view.Identity)
	s.Require().NoError(consentReply.Err)
	s.Require().NoError(<-session.ResolveConsent(consentReply.Consent, confirmation.Confirmed))
	view = awaitSessionView(s.T(), session, func(view SessionView) bool { return view.State == Ready })
	s.True(view.CanCompare)
	s.Equal("Please save this document.", view.Source)
	s.Contains(providerIDs(session.ComparisonChoices(view.Identity)), "microsoft")
	comparisonConsent := <-session.BeginComparison(view.Identity, []string{"microsoft"})
	s.Require().NoError(comparisonConsent.Err)
	s.Require().NoError(<-session.ResolveComparison(comparisonConsent.Consent, confirmation.Confirmed))
	view = awaitSessionView(s.T(), session, func(view SessionView) bool {
		return len(view.Comparison.Items) == 2 && view.Comparison.Items[0].State == Ready &&
			view.Comparison.Items[1].State == Ready
	})
	s.Equal("yandex", view.Comparison.Items[0].Provider)
	s.Equal("microsoft", view.Comparison.Items[1].Provider)
	s.NotEmpty(view.Comparison.Items[0].Result.Text)
	s.NotEmpty(view.Comparison.Items[1].Result.Text)
}

func awaitSessionView(t *testing.T, session *Session, matches func(SessionView) bool) SessionView {
	t.Helper()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for {
		view := session.View()
		if matches(view) {
			return view
		}
		select {
		case <-session.Changes():
		case <-timer.C:
			t.Fatalf("session state did not arrive: %#v", view)
		}
	}
}
