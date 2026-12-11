package translation

import (
	"os"
	"strings"
	"time"

	"runix/internal/preferences"
)

// Explicit opt-in; all state is private and all submitted text is synthetic.
func (s *serviceSuite) TestLiveProviderSmoke() {
	id := os.Getenv("RUNIX_TRANSLATION_PROVIDER_SMOKE")
	if id == "" {
		s.T().Skip("set RUNIX_TRANSLATION_PROVIDER_SMOKE to one provider ID for five synthetic operations")
	}
	valid := false
	for _, p := range Providers() {
		if p.ID == id {
			valid = true
		}
	}
	s.Require().True(valid, "choose a known provider ID")
	store := preferences.New(s.T().TempDir())
	manager := testNetworkManager(s.T(), store)
	service, err := NewService(store, manager)
	s.Require().NoError(err)
	defer service.Close()
	s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, id, true))
	status := service.RouteStatus(id)
	s.Require().Empty(status.Reason, "the recommended route must be configured before this explicit smoke")
	intent := service.NewIntent(s.T().Context())
	defer intent.Cancel()
	for index, sample := range []struct{ source, target, detected, text, word string }{
		{"en", "ru", "en", "Please save the document.", "документ"},
		{"ru", "en", "ru", "Пожалуйста, сохрани документ.", "document"},
		{"auto", "ru", "en", "Please save the document.", "документ"},
		{"auto", "en", "ru", "Пожалуйста, сохрани документ.", "document"},
		{"en", "ru", "en", "Please open \"C:\\Users\\Ada\\Documents\\report.txt\".\nThen save it 🙂.", "report.txt"},
	} {
		started := time.Now()
		result, translateErr := service.Translate(intent, Request{
			Provider: id, Source: sample.source, Target: sample.target, Text: sample.text,
		})
		s.Require().NoError(translateErr, "stop on the first failure; no retry or fallback")
		s.Require().Equal(id, result.Provider)
		s.Require().Equal(sample.detected, result.Source)
		s.Require().Equal(sample.target, result.Target)
		s.Require().True(strings.Contains(strings.ToLower(result.Text), sample.word), "synthetic semantic smoke failed")
		s.Require().False(result.SameLanguage || result.UnknownSource || result.UnchangedWarning)
		s.T().Logf("provider=%s case=%d route=%s detected=%s latency=%s",
			id, index+1, status.Route, result.Source, time.Since(started))
	}
}
