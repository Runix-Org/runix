package translation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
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
	choices.Provider = "unknown-provider"
	controller.Choose(choices)
	view := controller.View()
	s.Equal(Invalid, view.State)
	s.Equal(Unavailable, view.Failure.Category)
	s.Equal("привет", view.Source)
	s.Equal("unknown-provider", view.Choices.Provider)
	choices.Provider, choices.Source, choices.Target = "yandex", "en", "en"
	controller.Choose(choices)
	s.Equal(SameLanguage, controller.View().State)
	choices.Source = "not-a-language"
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

func (s *sessionSuite) TestProviderControlsRetainSourceAndRequireExplicitManualDispatch() {
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "result", Source: "en"}}}}
	settings := DefaultSettings()
	settings.AutoTranslate = false
	settings.EnabledProviders = nil
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("first")
	s.Equal(Disabled, controller.View().State)
	old := controller.View().Identity
	controller.Edit("second", false)
	s.ErrorIs(controller.TranslateNow(old), ErrStaleIntent)
	s.Empty(provider.snapshot())
	s.NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", true))
	view := controller.View()
	s.Equal(Disabled, view.State)
	s.Empty(view.Choices.Provider)
	s.Equal("second", view.Source)
	s.Empty(provider.snapshot(), "enabling a provider must not dispatch the current editor")
	choices := view.Choices
	choices.Provider = "yandex"
	controller.Choose(choices)
	view = controller.View()
	s.Equal(AwaitingInput, view.State)
	s.Equal("second", view.Source)
	s.NoError(controller.TranslateNow(view.Identity))
	ready := s.state(controller, Ready)
	s.Equal([]adapterCall{{"auto", "ru", "second"}}, provider.snapshot())
	s.NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false))
	_, err := controller.CopyTranslation(ready.Identity)
	s.ErrorIs(err, ErrStaleIntent)
	view = controller.View()
	s.Equal(Disabled, view.State)
	s.Equal("second", view.Source)
	s.Equal("result", view.Result.Text)
	s.True(view.ResultStale)
	s.False(view.CanCopy)
	s.Contains(view.Feedback, "Open Translation Settings")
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

func (s *sessionSuite) TestReplacementDuringProviderSpacingSendsOnlyLatestAndProviderOffCancels() {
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
	s.NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false))
	s.Equal(Disabled, s.state(controller, Disabled).State)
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

func (s *sessionSuite) TestEndingDisabledSessionCannotReviveCapturedWork() {
	provider := &recordingAdapter{}
	controller, _, _ := s.fixture(DefaultSettings(), provider)
	controller.Open("private")
	identity := controller.View().Identity
	controller.End()
	controller.Open("replacement")
	s.ErrorIs(controller.TranslateNow(identity), ErrStaleIntent)
	s.Equal("replacement", controller.View().Source)
	s.Empty(provider.snapshot())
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
	s.Require().NoError(<-controller.BeginComparison(ready.Identity, []string{"microsoft"}))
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
	s.Require().NoError(service.SetProviderEnabled(service.Snapshot().Revision, "microsoft", false))
	afterDisable := controller.View()
	s.Equal(Ready, afterDisable.Comparison.Items[0].State)
	s.Equal("основа", afterDisable.Comparison.Items[0].Result.Text)
	s.Equal(Disabled, afterDisable.Comparison.Items[1].State)
	controller.Edit("changed", false)
	_, err = controller.CopyComparison(promoted.Identity, failedRun, "microsoft")
	s.ErrorIs(err, ErrStaleIntent)
	s.ErrorIs(controller.UseComparison(promoted.Identity, failedRun, "microsoft"), ErrStaleIntent)
	s.Empty(controller.View().Comparison.Items)
}

func (s *sessionSuite) TestDisablingCurrentProviderRetainsStaleResultWithoutAutomaticSend() {
	provider := &recordingAdapter{replies: []adapterReply{{
		result: exchange{Text: "old result", Source: "en"},
	}}}
	controller, service, clock := s.fixture(authorizedSettings(), provider)
	controller.Open("exact source")
	pending := s.wait(clock)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	s.Error(pending.ctx.Err())
	ready := s.state(controller, Ready)
	s.Equal("old result", ready.Result.Text)

	s.NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false))
	view := controller.View()
	s.Equal("exact source", view.Source)
	s.Equal("old result", view.Result.Text)
	s.Empty(view.Result.Source)
	s.Empty(view.Result.Target)
	s.True(view.ResultStale)
	s.False(view.CanCopy)
	s.False(view.CanSwap)
	s.Contains(view.Feedback, "Open Translation Settings")
	s.Len(provider.snapshot(), 1)

	controller.Edit("new source", false)
	s.Equal(Disabled, controller.View().State)
	select {
	case <-clock.waits:
		s.Fail("disabled provider scheduled an automatic translation")
	default:
	}
}

func (s *sessionSuite) TestDisablePendingBlocksReplacementUntilExplicitChoice() {
	settings := authorizedSettings()
	settings.AutoTranslate = true
	settings.EnabledProviders = []string{"yandex", "microsoft"}
	yandex := &recordingAdapter{}
	microsoft := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "new result", Source: "en"}}}}
	engine := newEngine(map[string]adapter{"yandex": yandex, "microsoft": microsoft}, newTestOperationClock())
	service := newService(&memoryPreferenceStore{}, engine, settings)
	clock := &sessionClock{waits: make(chan sessionWait, 8)}
	controller := newSession(service, clock)
	s.T().Cleanup(func() { controller.Close(); service.Close() })

	controller.Open("exact text")
	pending := s.wait(clock)
	s.NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false))
	view := controller.View()
	s.Equal("microsoft", view.Choices.Provider)
	s.Equal("exact text", view.Source)
	s.Equal(AwaitingInput, view.State)
	s.Error(pending.ctx.Err())
	s.Empty(yandex.snapshot())
	s.Empty(microsoft.snapshot())
	select {
	case <-clock.waits:
		s.Fail("provider disable scheduled a replacement translation")
	default:
	}
	openingChoices := view.Choices
	snapshot := service.Snapshot()
	s.NoError(service.SaveProviderDefault(snapshot.Revision, "microsoft"))
	snapshot = service.Snapshot()
	s.NoError(service.SaveAutoTranslate(snapshot.Revision, false))
	snapshot = service.Snapshot()
	s.NoError(service.SaveLanguageDefaults(snapshot.Revision, LanguageDefaults{
		Source: "en", Target: "ru", ReverseTarget: "en",
	}))
	view = controller.View()
	s.Equal(openingChoices, view.Choices)
	s.Contains(view.Feedback, "provider is off")
	select {
	case <-clock.waits:
		s.Fail("preference saves released the no-send barrier")
	default:
	}

	choices := view.Choices
	choices.AutoTranslate = false
	controller.Choose(choices)
	choices.AutoTranslate = true
	controller.Choose(choices)
	select {
	case <-clock.waits:
		s.Fail("an automatic-translation preference change released the barrier")
	default:
	}
	controller.Choose(choices)
	replacement := s.wait(clock)
	s.Empty(microsoft.snapshot())
	close(replacement.fire)
	ready := s.state(controller, Ready)
	s.Equal("new result", ready.Result.Text)
	s.Equal([]adapterCall{{"auto", "ru", "exact text"}}, microsoft.snapshot())
}

func (s *sessionSuite) TestPreferenceSavesPreserveOpeningSessionAndWork() {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	provider := &recordingAdapter{replies: []adapterReply{{
		started: started, release: release, result: exchange{Text: "result", Source: "en"},
	}}}
	settings := authorizedSettings()
	settings.AutoTranslate = true
	settings.EnabledProviders = []string{"yandex", "microsoft"}
	engine := newEngine(map[string]adapter{
		"yandex": provider, "microsoft": &recordingAdapter{},
	}, newTestOperationClock())
	service := newService(&memoryPreferenceStore{}, engine, settings)
	clock := &sessionClock{waits: make(chan sessionWait, 8)}
	controller := newSession(service, clock)
	s.T().Cleanup(func() { controller.Close(); service.Close() })

	controller.Open("opening text")
	opening := controller.View()
	pending := s.wait(clock)
	before := service.Snapshot()
	s.NoError(service.SaveProviderDefault(before.Revision, "microsoft"))
	afterDefault := service.Snapshot()
	s.NoError(service.SaveAutoTranslate(afterDefault.Revision, false))
	afterAuto := service.Snapshot()
	changedLanguages := LanguageDefaults{Source: "en", Target: "ru", ReverseTarget: "en"}
	s.NoError(service.SaveLanguageDefaults(afterAuto.Revision, changedLanguages))
	afterLanguages := service.Snapshot()
	s.Equal(before.ProviderRevisions, afterLanguages.ProviderRevisions)
	s.Equal(opening.Choices, controller.View().Choices)
	s.Equal(Pending, controller.View().State)
	s.NoError(pending.ctx.Err())
	close(pending.fire)
	<-started
	s.Equal(Loading, controller.View().State)

	current := service.Snapshot()
	s.NoError(service.SaveProviderDefault(current.Revision, "yandex"))
	current = service.Snapshot()
	s.NoError(service.SaveAutoTranslate(current.Revision, true))
	current = service.Snapshot()
	s.NoError(service.SaveLanguageDefaults(current.Revision, opening.Choices.LanguageDefaults))
	s.Equal(Loading, controller.View().State)
	s.NoError(pending.ctx.Err())
	unblock()
	ready := s.state(controller, Ready)
	s.Equal("result", ready.Result.Text)

	current = service.Snapshot()
	s.NoError(service.SaveProviderDefault(current.Revision, "microsoft"))
	current = service.Snapshot()
	s.NoError(service.SaveAutoTranslate(current.Revision, false))
	current = service.Snapshot()
	s.NoError(service.SaveLanguageDefaults(current.Revision, changedLanguages))
	view := controller.View()
	s.Equal(Ready, view.State)
	s.Equal("result", view.Result.Text)
	s.Equal(opening.Choices, view.Choices)
}

func (s *sessionSuite) TestUnrelatedComparisonProviderChangePreservesOtherWork() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	settings.EnabledProviders = []string{"yandex", "google", "microsoft"}
	yandex := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "primary", Source: "en"}}}}
	googleStarted, googleRelease := make(chan struct{}), make(chan struct{})
	google := &recordingAdapter{replies: []adapterReply{{
		started: googleStarted, release: googleRelease, result: exchange{Text: "google", Source: "en"},
	}}}
	microsoft := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "microsoft", Source: "en"}}}}
	engine := newEngine(map[string]adapter{
		"yandex": yandex, "google": google, "microsoft": microsoft,
	}, newTestOperationClock())
	service := newService(&memoryPreferenceStore{}, engine, settings)
	controller := newSession(service, &sessionClock{waits: make(chan sessionWait, 8)})
	s.T().Cleanup(func() { controller.Close(); service.Close() })

	controller.Open("source")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	s.Require().NoError(<-controller.BeginComparison(ready.Identity, []string{"google", "microsoft"}))
	<-googleStarted
	comparison := s.comparisonState(controller, func(view SessionView) bool {
		return len(view.Comparison.Items) == 3 &&
			view.Comparison.Items[1].State == Pending && view.Comparison.Items[2].State == Ready
	})
	s.NoError(service.SetProviderEnabled(service.Snapshot().Revision, "google", false))
	view := controller.View()
	s.Equal(Ready, view.State)
	s.Equal("primary", view.Result.Text)
	s.True(view.CanCopy)
	s.Equal(Disabled, view.Comparison.Items[1].State)
	s.Equal(Ready, view.Comparison.Items[2].State)
	s.Equal("microsoft", view.Comparison.Items[2].Result.Text)

	close(googleRelease)
	controller.workers.Wait()
	view = controller.View()
	s.Equal(Ready, view.State)
	s.Equal("primary", view.Result.Text)
	s.Equal(Disabled, view.Comparison.Items[1].State)
	s.Equal("microsoft", view.Comparison.Items[2].Result.Text)
	_, err := controller.CopyComparison(comparison.Identity, comparison.Comparison.Run, "google")
	s.ErrorIs(err, ErrStaleIntent)

	s.NoError(service.SetProviderEnabled(service.Snapshot().Revision, "yandex", false))
	view = controller.View()
	s.Equal("source", view.Source)
	s.Equal("primary", view.Result.Text)
	s.True(view.ResultStale)
	s.False(view.CanCopy)
	s.False(view.CanSwap)
	s.Equal(Disabled, view.Comparison.Items[0].State)
	s.Equal("microsoft", view.Comparison.Items[2].Result.Text)
	_, err = controller.CopyComparison(comparison.Identity, comparison.Comparison.Run, "yandex")
	s.ErrorIs(err, ErrStaleIntent)
	s.ErrorIs(controller.UseComparison(comparison.Identity, comparison.Comparison.Run, "yandex"), ErrStaleIntent)
	s.NoError(controller.UseComparison(comparison.Identity, comparison.Comparison.Run, "microsoft"))
	s.Equal("microsoft", controller.View().Choices.Provider)
	s.False(controller.View().ResultStale)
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
