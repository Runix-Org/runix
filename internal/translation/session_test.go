package translation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"runix/internal/confirmation"
)

type sessionSuite struct{ suite.Suite }

func TestSessionSuite(t *testing.T) { suite.Run(t, new(sessionSuite)) }

type sessionWait struct {
	ctx   context.Context
	delay time.Duration
	fire  chan struct{}
}

type sessionClock struct{ waits chan sessionWait }

func (*sessionClock) Now() time.Time { return time.Time{} }
func (c *sessionClock) Wait(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	wait := sessionWait{ctx: ctx, delay: delay, fire: make(chan struct{})}
	select {
	case c.waits <- wait:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-wait.fire:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *sessionSuite) fixture(settings Settings, provider adapter) (*Session, *Service, *sessionClock) {
	engine := newEngine(map[string]adapter{"yandex": provider}, newTestOperationClock())
	service := newService(&memoryPreferenceStore{}, engine, settings)
	clock := &sessionClock{waits: make(chan sessionWait, 32)}
	controller := newSession(service, clock)
	s.T().Cleanup(func() { controller.Close(); service.Close() })
	return controller, service, clock
}

func authorizedSettings() Settings {
	settings := DefaultSettings()
	settings.CloudEnabled, settings.CloudConsentVersion = true, CloudNoticeVersion
	for _, provider := range Providers() {
		if provider.ID == "yandex" {
			settings.AcceptedProviderNotices[provider.ID] = provider.NoticeVersion
		}
	}
	return settings
}

func (s *sessionSuite) state(controller *Session, expected SessionState) SessionView {
	s.T().Helper()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		view := controller.View()
		if view.State == expected {
			return view
		}
		select {
		case <-controller.Changes():
		case <-timer.C:
			s.FailNow("session state did not arrive", "want %s, got %s", expected, view.State)
		}
	}
}

func (s *sessionSuite) wait(clock *sessionClock) sessionWait {
	s.T().Helper()
	select {
	case wait := <-clock.waits:
		return wait
	case <-time.After(time.Second):
		s.FailNow("debounce did not start")
		return sessionWait{}
	}
}

func (s *sessionSuite) TestDebouncePreeditExactSourceAndActionInvalidation() {
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "привет", Source: "en"}}}}
	controller, _, clock := s.fixture(authorizedSettings(), provider)
	controller.Open("")
	s.Equal(Idle, controller.View().State)
	controller.Edit("old", false)
	old := s.wait(clock)
	s.Equal(editDebounce, old.delay)
	controller.Edit("  hello\n🙂  ", true)
	s.Error(old.ctx.Err())
	s.Equal(AwaitingInput, controller.View().State)
	s.Error(controller.TranslateNow(controller.View().Identity))
	s.Empty(provider.snapshot())
	controller.Edit("  hello\n🙂  ", false)
	latest := s.wait(clock)
	close(latest.fire)
	ready := s.state(controller, Ready)
	s.Equal("  hello\n🙂  ", provider.snapshot()[0].text)
	s.True(ready.CanCopy)
	s.True(ready.CanSwap)
	s.True(ready.CanCompare)
	text, err := controller.CopyTranslation(ready.Identity)
	s.NoError(err)
	s.Equal("привет", text)
	controller.Edit("replacement", false)
	s.False(controller.View().CanCopy)
	_, err = controller.CopyTranslation(ready.Identity)
	s.ErrorIs(err, ErrStaleIntent)
	s.ErrorIs(controller.Swap(ready.Identity), ErrStaleIntent)
	controller.Edit("", false)
	s.Equal(Idle, controller.View().State)
	s.Empty(controller.View().Result.Text)
}

func (s *sessionSuite) TestTranslateNowSkipsDebounceButNeverDuplicatesLoading() {
	started, release := make(chan struct{}), make(chan struct{})
	provider := &recordingAdapter{replies: []adapterReply{{
		result: exchange{Text: "result", Source: "en"}, started: started, release: release,
	}}}
	controller, _, clock := s.fixture(authorizedSettings(), provider)
	controller.Open("hello")
	wait := s.wait(clock)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	<-started
	s.Error(wait.ctx.Err())
	view := s.state(controller, Loading)
	s.Equal(Busy, operationError(controller.TranslateNow(view.Identity)).Category)
	close(release)
	s.state(controller, Ready)
	s.Len(provider.snapshot(), 1)
}

// stubbornAdapter deliberately ignores context cancellation to exercise teardown and stale delivery.
type stubbornAdapter struct {
	mu         sync.Mutex
	calls      []string
	started    chan string
	release    <-chan struct{}
	firstError error
}

func (a *stubbornAdapter) translate(_ context.Context, _, _, text string) (exchange, error) {
	a.mu.Lock()
	a.calls = append(a.calls, text)
	first := len(a.calls) == 1
	a.mu.Unlock()
	a.started <- text
	if first {
		<-a.release
		if a.firstError != nil {
			return exchange{}, a.firstError
		}
	}
	return exchange{Text: "translated " + text, Source: "en"}, nil
}

func (s *sessionSuite) TestIgnoredCancellationAndStaleErrorsKeepOnlyLatestIntent() {
	for _, failure := range []error{nil, &Error{Category: AccessDenied}} {
		s.Run("stale "+categoryName(failure), func() {
			release := make(chan struct{})
			provider := &stubbornAdapter{started: make(chan string, 8), release: release, firstError: failure}
			controller, _, clock := s.fixture(authorizedSettings(), provider)
			controller.Open("A")
			close(s.wait(clock).fire)
			s.Equal("A", <-provider.started)
			controller.Edit("intermediate", false)
			intermediate := s.wait(clock)
			close(intermediate.fire)
			controller.Edit("B", false)
			close(s.wait(clock).fire)
			close(release)
			ready := s.state(controller, Ready)
			s.Equal("translated B", ready.Result.Text)
			s.Nil(ready.Failure)
			s.Equal("B", <-provider.started)
			provider.mu.Lock()
			calls := append([]string(nil), provider.calls...)
			provider.mu.Unlock()
			s.Equal([]string{"A", "B"}, calls)
		})
	}
}

func categoryName(err error) string {
	if err == nil {
		return "success"
	}
	return string(operationError(err).Category)
}

func (s *sessionSuite) TestManualPolicyChoicesValidationAndDefaultsStaySeparate() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "hello", Source: "ru"}},
		{result: exchange{Text: "hello", Source: "ru"}},
	}}
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("привет")
	s.Equal(AwaitingInput, controller.View().State)
	s.Empty(provider.snapshot())
	choices := controller.View().Choices
	choices.Provider = "google"
	controller.Choose(choices)
	view := controller.View()
	s.Equal(Invalid, view.State)
	s.Equal(Unavailable, view.Failure.Category)
	s.Equal("привет", view.Source)
	s.Equal("google", view.Choices.Provider)
	choices.Provider, choices.Source, choices.Target = "yandex", "en", "en"
	controller.Choose(choices)
	s.Equal(SameLanguage, controller.View().State)
	choices.Source = "fr"
	controller.Choose(choices)
	s.Equal(Invalid, controller.View().State)
	choices.Source, choices.Target = "auto", "ru"
	controller.Choose(choices)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	s.Equal("en", ready.Result.Target)
	s.Equal("ru", ready.Choices.Target)
	s.Equal("auto", ready.Choices.Source)
	s.NoError(<-controller.SaveLanguageDefaults(ready.Identity))
	s.Equal(choices.LanguageDefaults, service.Snapshot().Settings.LanguageDefaults)
	s.Equal("auto", service.Snapshot().Settings.Source)
}

func (s *sessionSuite) TestExplicitDefaultActionsSaveOnlyTheirCapturedPreference() {
	controller, service, _ := s.fixture(authorizedSettings(), &recordingAdapter{})
	controller.Open("привет")
	choices := controller.View().Choices
	choices.Provider = "yandex"
	choices.Source, choices.Target, choices.ReverseTarget = "auto", "ru", "en"
	choices.AutoReverse = true
	controller.Choose(choices)
	identity := controller.View().Identity
	before := service.Snapshot()
	s.NoError(<-controller.SaveProviderDefault(identity))
	providerSaved := service.Snapshot()
	s.Equal("yandex", providerSaved.Settings.DefaultProvider)
	s.Equal(before.Settings.LanguageDefaults, providerSaved.Settings.LanguageDefaults)
	s.Equal(before.Settings.AutoTranslate, providerSaved.Settings.AutoTranslate)

	identity = controller.View().Identity
	s.NoError(<-controller.SaveLanguageDefaults(identity))
	saved := service.Snapshot()
	s.Equal(choices.LanguageDefaults, saved.Settings.LanguageDefaults)
	s.Equal(providerSaved.Settings.DefaultProvider, saved.Settings.DefaultProvider)
	s.Equal(providerSaved.Settings.AutoTranslate, saved.Settings.AutoTranslate)
	s.Equal("auto", saved.Settings.Source)
	s.Equal("ru", saved.Settings.Target)
}

func (s *sessionSuite) TestSwapUsesCurrentActualDirectionAndResultOnly() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "перевод\nполный", Source: "en"}}}}
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("source")
	s.False(controller.View().CanSwap)
	s.NotEmpty(controller.View().SwapReason)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	s.NoError(controller.Swap(ready.Identity))
	view := controller.View()
	s.Equal("перевод\nполный", view.Source)
	s.Equal("ru", view.Choices.Source)
	s.Equal("en", view.Choices.Target)
	s.Equal("ru", view.Choices.ReverseTarget)
	s.Equal(AwaitingInput, view.State)
	s.False(view.CanCopy)
	s.Equal("auto", service.Snapshot().Settings.Source)
	s.NoError(controller.Swap(view.Identity))
	s.Equal("перевод\nполный", controller.View().Source)
	s.Equal("en", controller.View().Choices.Source)
}

func (s *sessionSuite) TestUnknownDirectionAndErrorsNeverEnableResultActions() {
	for _, reply := range []adapterReply{
		{result: exchange{Text: "unchanged"}},
		{err: &Error{Category: Network}},
	} {
		s.Run(categoryName(reply.err), func() {
			settings := authorizedSettings()
			settings.AutoTranslate = false
			controller, _, _ := s.fixture(settings, &recordingAdapter{replies: []adapterReply{reply}})
			controller.Open("unchanged")
			s.NoError(controller.TranslateNow(controller.View().Identity))
			expected := Ready
			if reply.err != nil {
				expected = Failed
			}
			view := s.state(controller, expected)
			s.False(view.CanSwap)
			s.False(view.CanCompare)
			if reply.err == nil {
				s.True(view.Result.UnchangedWarning)
				s.True(view.CanCopy)
			} else {
				s.False(view.CanCopy)
				s.Equal(Network, view.Failure.Category)
			}
		})
	}
}

func (s *sessionSuite) TestConsentCancelReplacementCloudOffAndExplicitCompletion() {
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "result", Source: "en"}}}}
	settings := DefaultSettings()
	settings.AutoTranslate = false
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("first")
	s.Equal(ConsentRequired, controller.View().State)
	first := <-controller.BeginConsent(controller.View().Identity)
	s.NoError(first.Err)
	controller.Edit("second", false)
	s.ErrorIs(<-controller.ResolveConsent(first.Consent, confirmation.Confirmed), ErrStaleIntent)
	s.False(service.Snapshot().Settings.CloudEnabled)
	cancelled := <-controller.BeginConsent(controller.View().Identity)
	s.NoError(cancelled.Err)
	s.ErrorIs(<-controller.ResolveConsent(cancelled.Consent, confirmation.Cancelled), ErrConsent)
	s.Empty(provider.snapshot())
	current := <-controller.BeginConsent(controller.View().Identity)
	s.NoError(current.Err)
	s.NoError(<-controller.ResolveConsent(current.Consent, confirmation.Confirmed))
	ready := s.state(controller, Ready)
	s.Equal("second", provider.snapshot()[0].text)
	s.NoError(service.DisableCloud())
	_, err := controller.CopyTranslation(ready.Identity)
	s.ErrorIs(err, ErrStaleIntent)
	s.Equal(ConsentRequired, controller.View().State)
	s.Empty(controller.View().Result.Text)
	pending := <-controller.BeginConsent(controller.View().Identity)
	s.NoError(pending.Err)
	s.NoError(service.DisableCloud())
	s.ErrorIs(<-controller.ResolveConsent(pending.Consent, confirmation.Confirmed), ErrStaleIntent)
}

func (s *sessionSuite) TestEndJoinsClearsAndReopenUsesCommittedDefaults() {
	started := make(chan struct{})
	provider := &recordingAdapter{replies: []adapterReply{{started: started, release: make(chan struct{})}}}
	controller, _, clock := s.fixture(authorizedSettings(), provider)
	controller.Open("private")
	close(s.wait(clock).fire)
	<-started
	old := controller.View().Identity
	controller.End()
	view := controller.View()
	s.False(view.Active)
	s.Empty(view.Source)
	s.Empty(view.Result.Text)
	controller.Open("")
	s.NotEqual(old.Session, controller.View().Identity.Session)
	s.Equal(Idle, controller.View().State)
	s.Equal("auto", controller.View().Choices.Source)
	s.ErrorIs(controller.Swap(old), ErrStaleIntent)
}

func (s *sessionSuite) TestCooldownSurvivesReopenAndRateWaitReplacement() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{{err: &Error{Category: RateLimited}}}}
	controller, _, _ := s.fixture(settings, provider)
	controller.Open("first")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	s.Equal(RateLimited, s.state(controller, Failed).Failure.Category)
	controller.End()
	controller.Open("second")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	view := s.state(controller, Failed)
	s.Equal(RateLimited, view.Failure.Category)
	s.Equal(defaultCooldown, view.Failure.RetryAfter)
	s.Len(provider.snapshot(), 1)
}

func (s *sessionSuite) TestFailedDefaultsKeepCommittedPolicyAndSessionChoices() {
	controller, service, _ := s.fixture(authorizedSettings(), &recordingAdapter{})
	store, ok := service.store.(*memoryPreferenceStore)
	s.Require().True(ok)
	store.updateErr = errors.New("synthetic save failure")
	controller.Open("")
	choices := controller.View().Choices
	choices.Target, choices.ReverseTarget = "en", "ru"
	controller.Choose(choices)
	s.ErrorIs(<-controller.SaveLanguageDefaults(controller.View().Identity), ErrSave)
	s.Equal(authorizedSettings().LanguageDefaults, service.Snapshot().Settings.LanguageDefaults)
	s.Equal(authorizedSettings().AutoTranslate, service.Snapshot().Settings.AutoTranslate)
	s.Equal("en", controller.View().Choices.Target)
	s.Equal(Idle, controller.View().State)
}

type blockingSessionStore struct {
	memoryPreferenceStore
	entered chan struct{}
	release <-chan struct{}
}

func (b *blockingSessionStore) Update(update func(map[string]json.RawMessage) error) error {
	close(b.entered)
	<-b.release
	return b.memoryPreferenceStore.Update(update)
}

func (s *sessionSuite) TestPersistenceNeverBlocksEditsOrPublishesUncommittedPolicy() {
	controller, service, _ := s.fixture(authorizedSettings(), &recordingAdapter{})
	release := make(chan struct{})
	store := &blockingSessionStore{entered: make(chan struct{}), release: release}
	service.store = store
	controller.Open("")
	choices := controller.View().Choices
	choices.Target, choices.ReverseTarget = "en", "ru"
	controller.Choose(choices)
	result := controller.SaveLanguageDefaults(controller.View().Identity)
	<-store.entered
	// A blocked writer holds Service.mu. Neither snapshot nor edits may acquire it.
	controller.Edit("new committed text", false)
	s.Equal("new committed text", controller.View().Source)
	s.Equal(authorizedSettings().LanguageDefaults, service.Snapshot().Settings.LanguageDefaults)
	close(release)
	s.NoError(<-result)
	s.Equal(choices.LanguageDefaults, service.Snapshot().Settings.LanguageDefaults)
	s.Equal(authorizedSettings().AutoTranslate, service.Snapshot().Settings.AutoTranslate)
	s.Equal("new committed text", controller.View().Source)
}

func (s *sessionSuite) TestReplacementDuringProviderSpacingSendsOnlyLatestAndCloudOffCancels() {
	provider := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "first result", Source: "en"}},
		{result: exchange{Text: "latest result", Source: "en"}},
	}}
	settings := authorizedSettings()
	settings.AutoTranslate = false
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("first")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	s.state(controller, Ready)
	clock, ok := service.engine.clock.(*testOperationClock)
	s.Require().True(ok)
	waits := make(chan context.Context, 4)
	proceed := make(chan struct{})
	clock.mu.Lock()
	clock.wait = func(ctx context.Context, _ time.Duration) error {
		waits <- ctx
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-proceed:
			return ctx.Err()
		}
	}
	clock.mu.Unlock()
	controller.Edit("obsolete", false)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	old := <-waits
	controller.Edit("latest", false)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	<-waits
	s.Error(old.Err())
	proceed <- struct{}{}
	s.Equal("latest result", s.state(controller, Ready).Result.Text)
	s.Equal([]adapterCall{{"auto", "ru", "first"}, {"auto", "ru", "latest"}}, provider.snapshot())
	controller.Edit("revoked", false)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	pending := <-waits
	s.NoError(service.DisableCloud())
	s.Equal(ConsentRequired, s.state(controller, ConsentRequired).State)
	s.Error(pending.Err())
	s.Len(provider.snapshot(), 2)
}

func (s *sessionSuite) TestComparisonAndClearRejectCapturedOldResults() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "result", Source: "en"}}}}
	controller, _, _ := s.fixture(settings, provider)
	controller.Open("  exact source\n")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	request, result, err := controller.ComparisonSnapshot(ready.Identity)
	s.NoError(err)
	s.Equal("  exact source\n", request.Text)
	s.Equal("en", request.Source)
	s.Equal("ru", request.Target)
	s.False(request.AutoReverse)
	s.Equal("result", result.Text)
	s.NoError(controller.Clear(ready.Identity))
	s.Equal(Idle, controller.View().State)
	s.Empty(controller.View().Source)
	_, _, err = controller.ComparisonSnapshot(ready.Identity)
	s.ErrorIs(err, ErrStaleIntent)
	controller.Edit("new text", false)
	s.ErrorIs(controller.Clear(ready.Identity), ErrStaleIntent)
	s.Equal("new text", controller.View().Source)
}

func (s *sessionSuite) TestEndingSessionCancelsCapturedConsentAndReopenCannotReviveIt() {
	controller, service, _ := s.fixture(DefaultSettings(), &recordingAdapter{})
	controller.Open("private")
	first := <-controller.BeginConsent(controller.View().Identity)
	s.NoError(first.Err)
	controller.End()
	s.Error(first.Consent.Notice.Context().Err())
	controller.Open("replacement")
	s.ErrorIs(<-controller.ResolveConsent(first.Consent, confirmation.Confirmed), ErrStaleIntent)
	s.False(service.Snapshot().Settings.CloudEnabled)
	s.Equal("replacement", controller.View().Source)
}

func (s *sessionSuite) TestComparisonReusesPrimaryPromotesRetriesAndInvalidatesStaleActions() {
	settings := authorizedSettings()
	settings.DefaultProvider, settings.LanguageDefaults = "yandex", LanguageDefaults{Source: "en", Target: "ru"}
	settings.AutoTranslate = false
	settings.EnabledProviders = []string{"yandex", "microsoft"}
	yandex := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "основа", Source: "en"}}}}
	microsoft := &recordingAdapter{replies: []adapterReply{
		{err: errors.New("synthetic failure")},
		{result: exchange{Text: "перевод", Source: "en"}},
	}}
	engine := newEngine(map[string]adapter{"yandex": yandex, "microsoft": microsoft}, newTestOperationClock())
	service := newService(&memoryPreferenceStore{}, engine, settings)
	clock := &sessionClock{waits: make(chan sessionWait, 8)}
	controller := newSession(service, clock)
	s.T().Cleanup(func() { controller.Close(); service.Close() })
	controller.Open("hello")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	s.Equal([]string{"microsoft"}, providerIDs(controller.ComparisonChoices(ready.Identity)))
	s.Empty(microsoft.snapshot())
	consentReply := <-controller.BeginComparison(ready.Identity, []string{"microsoft"})
	s.Require().NoError(consentReply.Err)
	s.Require().NotNil(consentReply.Consent)
	s.Empty(microsoft.snapshot())
	s.ErrorIs(<-controller.ResolveComparison(consentReply.Consent, confirmation.Cancelled), ErrConsent)
	s.Empty(microsoft.snapshot())
	consentReply = <-controller.BeginComparison(ready.Identity, []string{"microsoft"})
	s.Require().NoError(consentReply.Err)
	s.Empty(microsoft.snapshot())
	s.NoError(<-controller.ResolveComparison(consentReply.Consent, confirmation.Confirmed))
	comparison := s.comparisonState(controller, func(view SessionView) bool {
		return len(view.Comparison.Items) == 2 && view.Comparison.Items[1].State == Failed
	})
	s.Equal(Ready, comparison.Comparison.Items[0].State)
	s.Equal("основа", comparison.Comparison.Items[0].Result.Text)
	s.Len(yandex.snapshot(), 1)
	s.Len(microsoft.snapshot(), 1)
	failedRun := comparison.Comparison.Run
	s.NoError(controller.RetryComparison(comparison.Identity, failedRun, "microsoft"))
	comparison = s.comparisonState(controller, func(view SessionView) bool {
		return len(view.Comparison.Items) == 2 && view.Comparison.Items[1].State == Ready
	})
	copyText, err := controller.CopyComparison(comparison.Identity, failedRun, "microsoft")
	s.NoError(err)
	s.Equal("перевод", copyText)
	s.NoError(controller.UseComparison(comparison.Identity, failedRun, "microsoft"))
	promoted := controller.View()
	s.Equal("microsoft", promoted.Choices.Provider)
	s.Equal("перевод", promoted.Result.Text)
	s.Equal(failedRun, promoted.Comparison.Run)
	s.Len(promoted.Comparison.Items, 2)
	s.Len(yandex.snapshot(), 1)
	s.Len(microsoft.snapshot(), 2)
	controller.Edit("changed", false)
	_, err = controller.CopyComparison(promoted.Identity, failedRun, "microsoft")
	s.ErrorIs(err, ErrStaleIntent)
	s.ErrorIs(controller.UseComparison(promoted.Identity, failedRun, "microsoft"), ErrStaleIntent)
	s.Empty(controller.View().Comparison.Items)
}

func providerIDs(providers []Provider) []string {
	ids := make([]string, len(providers))
	for index := range providers {
		ids[index] = providers[index].ID
	}
	return ids
}

func (s *sessionSuite) comparisonState(controller *Session, matches func(SessionView) bool) SessionView {
	s.T().Helper()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		view := controller.View()
		if matches(view) {
			return view
		}
		select {
		case <-controller.Changes():
		case <-timer.C:
			s.FailNow("comparison state did not arrive", "got %#v", view.Comparison)
		}
	}
}
