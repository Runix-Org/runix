package translationview

import (
	"testing"

	"github.com/stretchr/testify/suite"

	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/translation"
)

type AdapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

func (s *AdapterSuite) TestVerifiedLanguageChoicesFollowCurrentCounterpart() {
	provider := translation.Providers()[0]
	source := translation.LanguageChoices(provider, true, "ru")
	target := translation.LanguageChoices(provider, false, "auto")
	s.Require().Len(source, 3)
	s.Equal("auto", source[0].ID)
	s.True(source[0].Available)
	s.Equal("en", source[1].ID)
	s.True(source[1].Available)
	s.Equal("ru", target[1].ID)
	s.True(target[1].Available)
}

func (s *AdapterSuite) TestUnavailableProviderChoicesRemainDisabled() {
	items := translation.ProviderChoices(translation.Providers())
	s.Require().Len(items, 4)
	s.True(items[0].Available)
	for _, item := range items[1:] {
		s.False(item.Available)
		s.NotEmpty(item.Reason)
	}
}

func (s *AdapterSuite) TestCapturedIdentityRejectsStaleCommands() {
	service, err := translation.NewService(preferences.New(s.T().TempDir()))
	s.Require().NoError(err)
	defer service.Close()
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
	s.Equal("copy", ready.ID)
	s.True(ready.Enabled)
	for _, state := range []translation.SessionState{
		translation.Loading, translation.SameLanguage, translation.Idle, translation.Invalid,
	} {
		s.False(primaryAction(translation.SessionView{Active: true, State: state}).Enabled)
	}
	for _, state := range []translation.SessionState{
		translation.ConsentRequired, translation.AwaitingInput, translation.Pending, translation.Failed,
	} {
		s.True(primaryAction(translation.SessionView{Active: true, State: state}).Enabled)
		s.False(primaryAction(translation.SessionView{Active: true, Preedit: true, State: state}).Enabled)
	}
}

func (s *AdapterSuite) TestDisabledAndStaleActionsNeverReachEditorOrDefaults() {
	service, err := translation.NewService(preferences.New(s.T().TempDir()))
	s.Require().NoError(err)
	defer service.Close()
	session := translation.NewSession(service)
	defer session.Close()
	session.Open("")
	a := &Adapter{session: session, savingDefaults: true}
	identity := identityKey(session.View().Identity)
	committed := service.Snapshot()
	for _, id := range []string{
		"copy", "copy-source", "clear", "swap", "primary", "default-provider", "default-languages",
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

func (s *AdapterSuite) TestCopyFeedbackNeverContainsTranslationText() {
	message := copiedTranslationNotice()
	s.Equal(notifications.Ephemeral, message.Persistence)
	s.Equal(notifications.Success, message.Severity)
	s.Empty(message.Message)
	s.Empty(message.Details)
	s.Empty(message.SessionDetails)
	s.Empty(message.Actions)
}
