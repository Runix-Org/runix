package translationview

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	"runix/internal/choices"
	"runix/internal/datadb"
	"runix/internal/networksettings"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/secretstorage"
	"runix/internal/translation"
)

type isolatedRoundTripper func(*http.Request) (*http.Response, error)

func (roundTrip isolatedRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

func isolatedClient() *http.Client {
	return &http.Client{Transport: isolatedRoundTripper(func(*http.Request) (*http.Response, error) {
		panic("offline translation test attempted a network request")
	})}
}

func offlineService(t *testing.T) (*translation.Service, func()) {
	t.Helper()
	data, err := datadb.Open(t.Context(), datadb.Environment{DataHome: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, data.Close(context.Background())) })
	store := preferences.NewDatabase(data)
	secrets, err := secretstorage.New(store)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := networksettings.New(store, secrets)
	if err != nil {
		secrets.Close()
		t.Fatal(err)
	}
	manager.Client().Transport = isolatedClient().Transport
	service, err := translation.NewService(store, manager)
	if err != nil {
		manager.Close()
		secrets.Close()
		t.Fatal(err)
	}
	return service, func() { service.Close(); manager.Close(); secrets.Close() }
}

type AdapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

func (s *AdapterSuite) TestSessionLanguageChoiceProjectionIncludesAutomaticAndPreferredChoices() {
	provider := translation.Providers()[0]
	source := translation.SessionLanguageChoices(provider, true, []string{"ru", "en"}, "auto")
	target := translation.SessionLanguageChoices(provider, false, []string{"ru", "en"}, "automatic")
	s.Require().NotEmpty(source)
	s.Equal("auto", source[0].ID)
	s.Equal("ru", source[1].ID)
	s.Equal("en", source[2].ID)
	s.Equal("automatic", target[0].ID)
	s.Equal("ru", target[1].ID)
	fr := findChoice(target, "fr")
	s.True(fr.Available, "source pair restrictions must not hide a target choice")
	unavailable := translation.SessionLanguageChoices(provider, false, nil, "zz")
	s.False(findChoice(unavailable, "zz").Available)
}

func findChoice(items []choices.Item, id string) choices.Item {
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	return choices.Item{}
}

func (s *AdapterSuite) TestProviderChoicesReflectAvailability() {
	items := translation.ProviderChoices(translation.Providers())
	s.Require().Len(items, 4)
	s.Equal("yandex", items[0].ID)
	s.True(items[0].Available)
	s.Equal("google", items[1].ID)
	s.True(items[1].Available)
	s.Equal("deepl", items[2].ID)
	s.True(items[2].Available)
	s.Equal("microsoft", items[3].ID)
	s.True(items[3].Available)
}

func (s *AdapterSuite) TestCapturedIdentityRejectsStaleCommands() {
	service, closeService := offlineService(s.T())
	defer closeService()
	session := translation.NewSession(service)
	defer session.Close()
	session.Open("private source")
	old := session.View().Identity
	session.Edit("current private source", false)
	a := &Adapter{session: session}
	for _, key := range []string{identityKey(old), "", "8:12", "8:x:4", "-1:12:4", "8:12:4:5"} {
		a.dispatch(command{Action: "edit", ContextKey: key, Text: "stale replacement"})
		s.Equal("current private source", session.View().Source, key)
	}
	current := translation.SessionIdentity{Session: 1<<63 + 1, Revision: 1<<63 + 2, Operation: 1<<63 + 3}
	decoded, ok := parseIdentity(identityKey(current))
	s.True(ok)
	s.Equal(current, decoded, "identities must not lose precision through QML numbers")
}

func (s *AdapterSuite) TestPrimaryActionTracksTranslationEligibility() {
	ready := primaryAction(translation.SessionView{Active: true, State: translation.Ready, CanCopy: true})
	s.Equal("primary", ready.ID)
	s.Equal("Translate Now", ready.Label)
	s.True(ready.Enabled)
	for _, state := range []translation.SessionState{
		translation.Loading, translation.SameLanguage, translation.Idle, translation.Invalid,
	} {
		s.False(primaryAction(translation.SessionView{Active: true, State: state}).Enabled)
	}
	for _, state := range []translation.SessionState{
		translation.AwaitingInput, translation.Pending, translation.Failed,
	} {
		s.True(primaryAction(translation.SessionView{Active: true, State: state}).Enabled)
		s.False(primaryAction(translation.SessionView{Active: true, Preedit: true, State: state}).Enabled)
	}
	disabledView := translation.SessionView{
		Active: true, State: translation.Disabled, Choices: translation.SessionChoices{Provider: "google"},
	}
	disabled := primaryAction(disabledView)
	s.False(disabled.Enabled)
	s.Equal("This provider is off. Enable it in Settings to send text.", status(disabledView))
	disabledView.Choices.Provider = ""
	s.Equal("No provider is enabled. Open Translator Settings to enable one.", status(disabledView))
}

func (s *AdapterSuite) TestDisabledAndStaleActionsNeverReachEditorOrDefaults() {
	service, closeService := offlineService(s.T())
	defer closeService()
	session := translation.NewSession(service)
	defer session.Close()
	session.Open("")
	a := &Adapter{service: service, session: session, savingDefaults: true}
	identity := identityKey(session.View().Identity)
	committed := service.Snapshot()
	for _, id := range []string{
		"copy", "copy-source", "clear", "swap", "primary", "default-provider",
	} {
		a.dispatch(command{Action: id, ContextKey: identity})
	}
	s.Equal(uint64(0), a.effectSequence)
	s.Equal(committed, service.Snapshot())
	session.Edit("current source", true)
	for _, id := range []string{"paste-source", "change-provider", "change-source", "change-target", "open-settings"} {
		a.dispatch(command{Action: id, ContextKey: identity})
		a.dispatch(command{Action: id, ContextKey: identityKey(session.View().Identity)})
	}
	s.Equal(uint64(0), a.effectSequence)
	s.Equal("current source", session.View().Source)
}

func (s *AdapterSuite) TestCopySourceActionUsesExactNonemptySourceEligibility() {
	service, closeService := offlineService(s.T())
	defer closeService()
	session := translation.NewSession(service)
	defer session.Close()
	a := &Adapter{service: service, session: session}
	copySource := func(view translation.SessionView) action {
		for _, candidate := range a.actions(view) {
			if candidate.ID == "copy-source" {
				return candidate
			}
		}
		s.FailNow("missing copy-source action")
		return action{}
	}
	view := translation.SessionView{Active: true, Source: "  \n🙂  "}
	s.True(copySource(view).Enabled)
	view.Source = ""
	s.False(copySource(view).Enabled)
	view.Source, view.Preedit = "text", true
	s.True(copySource(view).Enabled)
}

func (s *AdapterSuite) TestCopyDeliveryReportsFailureButSuppressesObsoleteIntent() {
	service, closeService := offlineService(s.T())
	defer closeService()
	session := translation.NewSession(service)
	defer session.Close()
	session.Open("old source")
	oldIdentity := session.View().Identity
	a := &Adapter{session: session}
	session.Edit("replacement", false)
	a.finishCopy(oldIdentity, "copy-source", true)
	s.Empty(a.effect, "obsolete copies must not produce feedback")
	s.Equal(uint64(0), a.effectSequence)

	current := session.View().Identity
	a.finishCopy(current, "copy", false)
	s.Equal("copy-failed", a.effect)
	s.Equal(identityKey(current), a.effectContextKey)
	s.Equal(uint64(1), a.effectSequence)
	s.Equal("Could not copy the text. Try again.", a.uiError)
}

func (s *AdapterSuite) TestCopyFeedbackNeverContainsTranslationText() {
	message := copiedTranslationNotice()
	s.Equal(notifications.Ephemeral, message.Persistence)
	s.Equal(notifications.Success, message.Severity)
	s.Empty(message.Message)
	s.Empty(message.Details)
	s.Empty(message.SessionDetails)
	s.Empty(message.Actions)
}

func (s *AdapterSuite) TestDefaultActionRequiresAnEnabledProvider() {
	service, closeService := offlineService(s.T())
	defer closeService()
	session := translation.NewSession(service)
	defer session.Close()
	session.Open("")
	a := &Adapter{service: service, session: session}
	defaultAction := func() action {
		for _, candidate := range a.actions(session.View()) {
			if candidate.ID == "default-provider" {
				return candidate
			}
		}
		s.FailNow("missing default provider action")
		return action{}
	}
	s.True(defaultAction().Enabled)
	for _, id := range service.Snapshot().Settings.EnabledProviders {
		s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, id, false))
	}
	s.False(defaultAction().Enabled)
	current := session.View()
	a.dispatch(command{Action: "default-provider", ContextKey: identityKey(current.Identity)})
	s.Empty(service.Snapshot().Settings.DefaultProvider)
}
