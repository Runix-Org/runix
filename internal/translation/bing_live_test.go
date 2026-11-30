package translation

import (
	"os"
	"strings"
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
	service, err := NewService(store, manager.Client())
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
