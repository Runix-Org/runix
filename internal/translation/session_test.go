package translation

import (
	"context"
	"errors"
	"strings"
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
	settings := enabledSettings()
	settings.PreferredLanguages = []string{"ru"}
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
	provider := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "  こんにちは\nمرحبا 🙂\nдобрый день  ", Source: "en"}},
	}}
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
	s.Equal("  こんにちは\nمرحبا 🙂\nдобрый день  ", text)
	controller.Edit("replacement", false)
	s.False(controller.View().CanCopy)
	_, err = controller.CopyTranslation(ready.Identity)
	s.ErrorIs(err, ErrStaleIntent)
	s.ErrorIs(controller.Swap(ready.Identity), ErrStaleIntent)
	controller.Edit("", false)
	s.Equal(Idle, controller.View().State)
	s.Empty(controller.View().Result.Text)
}

func (s *sessionSuite) TestCopySourcePreservesExactContentAndRejectsEmptyOrStaleSource() {
	controller, _, _ := s.fixture(authorizedSettings(), &recordingAdapter{})
	controller.Open("  first line\n二行目 🙂\n ")
	identity := controller.View().Identity
	text, err := controller.CopySource(identity)
	s.NoError(err)
	s.Equal("  first line\n二行目 🙂\n ", text)
	controller.Edit(" \n\t", false)
	text, err = controller.CopySource(controller.View().Identity)
	s.NoError(err)
	s.Equal(" \n\t", text, "whitespace-only source remains exact source content")
	controller.Edit("committed", true)
	text, err = controller.CopySource(controller.View().Identity)
	s.NoError(err)
	s.Equal("committed", text, "committed source remains copyable during preedit")
	controller.Edit("", false)
	_, err = controller.CopySource(controller.View().Identity)
	s.ErrorIs(err, ErrStaleIntent)
	_, err = controller.CopySource(identity)
	s.ErrorIs(err, ErrStaleIntent)
}

func (s *sessionSuite) TestTranslateNowSkipsDebounceButNeverDuplicatesLoading() {
	started, release := make(chan struct{}), make(chan struct{})
	provider := &recordingAdapter{replies: []adapterReply{{
		result: exchange{Text: "result", Source: "en"}, started: started, release: release,
	}, {result: exchange{Text: "new result", Source: "en"}}}}
	controller, _, clock := s.fixture(authorizedSettings(), provider)
	controller.Open("hello")
	wait := s.wait(clock)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	<-started
	s.Error(wait.ctx.Err())
	view := s.state(controller, Loading)
	s.Equal(Busy, operationError(controller.TranslateNow(view.Identity)).Category)
	close(release)
	first := s.state(controller, Ready)
	s.Len(provider.snapshot(), 1)
	s.Require().NoError(controller.TranslateNow(first.Identity))
	_, err := controller.CopyTranslation(first.Identity)
	s.Error(err)
	s.Equal("new result", s.state(controller, Ready).Result.Text)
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

func (s *sessionSuite) TestSessionModesResolveTargetsWithoutChangingPreferences() {
	settings := authorizedSettings()
	settings.PreferredLanguages = []string{"ru", "en"}
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "hello", Source: "en"}}}}
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("привет")
	view := controller.View()
	s.Equal("auto", view.Choices.Source)
	s.Equal("automatic", view.Choices.Target)
	s.Equal("ru", view.EffectiveTarget)
	s.Equal([]string{"ru", "en"}, view.PreferredLanguages)
	choices := view.Choices
	choices.Source, choices.Target = "en", "automatic"
	controller.Choose(choices)
	s.Equal("ru", controller.View().EffectiveTarget)
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	s.Equal("ru", ready.Result.Target)
	s.Equal(ready.Identity, ready.Result.Identity)
	s.Empty(ready.DetectedSource)
	s.Equal("ru", ready.EffectiveTarget)
	s.Equal([]string{"ru", "en"}, service.Snapshot().Settings.PreferredLanguages)
}

func (s *sessionSuite) TestProviderDefaultActionDoesNotChangeSessionOrLanguagePolicy() {
	controller, service, _ := s.fixture(authorizedSettings(), &recordingAdapter{})
	controller.Open("привет")
	identity := controller.View().Identity
	before := service.Snapshot()
	s.NoError(<-controller.SaveProviderDefault(identity))
	saved := service.Snapshot()
	s.Equal(before.Settings.PreferredLanguages, saved.Settings.PreferredLanguages)
	s.Equal(before.Settings.AutoTranslate, saved.Settings.AutoTranslate)
	s.Equal(identity, controller.View().Identity)
}

func (s *sessionSuite) TestSwapRequiresFreshResultAndStagesExactPreliminaryReverseText() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	exact := "  " + strings.Repeat("Полный перевод — 訳文 🙂\n", 80) + "  "
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: exact, Source: "en"}}}}
	controller, service, _ := s.fixture(settings, provider)
	controller.Open("source\nexact")
	view := controller.View()
	s.False(view.CanSwap)
	s.ErrorIs(controller.Swap(view.Identity), ErrStaleIntent)
	s.NoError(controller.TranslateNow(view.Identity))
	ready := s.state(controller, Ready)
	copied, err := controller.CopyTranslation(ready.Identity)
	s.Require().NoError(err)
	s.Equal(exact, copied)
	s.Require().NoError(controller.Swap(ready.Identity))
	view = controller.View()
	copied, err = controller.CopySource(view.Identity)
	s.Require().NoError(err)
	s.Equal(exact, copied)
	_, err = controller.CopyTranslation(view.Identity)
	s.ErrorIs(err, ErrStaleIntent)
	s.Equal(exact, view.Source)
	s.Equal("ru", view.Choices.Source)
	s.Equal("en", view.Choices.Target)
	s.Equal("source\nexact", view.Result.Text)
	s.Equal("ru", view.Result.Source)
	s.Equal("en", view.Result.Target)
	s.Equal("yandex", view.Result.Provider)
	s.True(view.ResultStale)
	s.True(view.ResultPreliminary)
	s.False(view.CanCopy)
	s.False(view.CanSwap)
	s.False(view.CanCompare)
	s.ErrorIs(controller.Swap(view.Identity), ErrStaleIntent)
	s.Equal([]adapterCall{{"auto", "ru", "source\nexact"}}, provider.snapshot())
	s.Equal(settings.PreferredLanguages, service.Snapshot().Settings.PreferredLanguages)
}

func (s *sessionSuite) TestManualReverseFailureRetainsPreliminaryUntilFreshReplacement() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "first translation", Source: "en"}},
		{err: &Error{Category: Network}},
		{result: exchange{Text: "new back translation", Source: "ru"}},
	}}
	controller, _, _ := s.fixture(settings, provider)
	controller.Open("original source")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	s.NoError(controller.Swap(ready.Identity))
	preliminary := controller.View()
	s.True(preliminary.ResultPreliminary)
	s.Equal("original source", preliminary.Result.Text)
	s.Equal("ru", preliminary.Result.Source)
	s.Equal("en", preliminary.Result.Target)
	s.NoError(controller.TranslateNow(preliminary.Identity))
	failed := s.state(controller, Failed)
	s.True(failed.ResultStale)
	s.True(failed.ResultPreliminary)
	s.Equal("original source", failed.Result.Text)
	s.Equal("ru", failed.Result.Source)
	s.Equal("en", failed.Result.Target)
	s.Equal(Network, failed.Failure.Category)
	s.NoError(controller.TranslateNow(failed.Identity))
	fresh := s.state(controller, Ready)
	s.Equal("new back translation", fresh.Result.Text)
	s.False(fresh.ResultStale)
	s.False(fresh.ResultPreliminary)
	s.Equal("ru", fresh.Result.Source)
	s.Equal("en", fresh.Result.Target)
	s.Equal([]adapterCall{
		{"auto", "ru", "original source"},
		{"ru", "en", "first translation"},
		{"ru", "en", "first translation"},
	}, provider.snapshot())
}

func (s *sessionSuite) TestAutomaticSwapSchedulesOneDebouncedReverseRun() {
	settings := authorizedSettings()
	settings.AutoTranslate = true
	provider := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "first translation", Source: "en"}},
		{result: exchange{Text: "different reverse result", Source: "ru"}},
	}}
	controller, _, clock := s.fixture(settings, provider)
	controller.Open("original source")
	first := s.wait(clock)
	s.Equal(editDebounce, first.delay)
	close(first.fire)
	ready := s.state(controller, Ready)
	s.NoError(controller.Swap(ready.Identity))
	preliminary := controller.View()
	s.True(preliminary.ResultPreliminary)
	s.Equal("original source", preliminary.Result.Text)
	reverse := s.wait(clock)
	s.Equal(editDebounce, reverse.delay)
	close(reverse.fire)
	fresh := s.state(controller, Ready)
	s.Equal("different reverse result", fresh.Result.Text)
	s.False(fresh.ResultPreliminary)
	s.Equal([]adapterCall{
		{"auto", "ru", "original source"},
		{"ru", "en", "first translation"},
	}, provider.snapshot())
}

func (s *sessionSuite) TestEditsRetainPriorResultMetadataButWhitespaceClearsIt() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "old result", Source: "en"}}}}
	controller, _, _ := s.fixture(settings, provider)
	controller.Open("source")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	controller.Edit("changed", false)
	stale := controller.View()
	s.Equal("old result", stale.Result.Text)
	s.Equal(ready.Result.Source, stale.Result.Source)
	s.Equal(ready.Result.Target, stale.Result.Target)
	s.Equal(ready.Result.Provider, stale.Result.Provider)
	s.True(stale.ResultStale)
	s.False(stale.ResultPreliminary)
	s.False(stale.CanCopy)
	s.False(stale.CanCompare)
	controller.Edit(" \n\t", false)
	s.Empty(controller.View().Result.Text)
	s.False(controller.View().ResultStale)
}

func (s *sessionSuite) TestLanguageChoiceRetainsOldMetadataForNeutralNoTarget() {
	settings := authorizedSettings()
	settings.AutoTranslate = false
	provider := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "old result", Source: "en"}}}}
	controller, _, _ := s.fixture(settings, provider)
	controller.Open("source")
	s.NoError(controller.TranslateNow(controller.View().Identity))
	ready := s.state(controller, Ready)
	choices := ready.Choices
	choices.Source, choices.Target = "ru", "automatic"
	controller.Choose(choices)
	view := s.state(controller, NoSuitableTarget)
	s.Equal("old result", view.Result.Text)
	s.Equal(ready.Result.Provider, view.Result.Provider)
	s.Equal(ready.Result.Source, view.Result.Source)
	s.Equal(ready.Result.Target, view.Result.Target)
	s.True(view.ResultStale)
	s.False(view.ResultPreliminary)
	s.False(view.CanCopy)
	s.False(view.CanSwap)
	s.False(view.CanCompare)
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
	settings := authorizedSettings()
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
	s.Contains(view.Feedback, "Open Translator Settings")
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
	s.Equal("ru", controller.View().EffectiveTarget)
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
	s.Nil(request.PreferredLanguages)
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
	controller, _, _ := s.fixture(authorizedSettings(), provider)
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
	settings.DefaultProvider, settings.PreferredLanguages = "yandex", []string{"ru", "en"}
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
	s.Equal(ready.Identity, comparison.Comparison.Items[0].Result.Identity)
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
	s.NotEqual(ready.Result.Identity, comparison.Comparison.Items[1].Result.Identity)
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
	s.Empty(afterDisable.Comparison.Items)
	s.True(afterDisable.ResultStale)
	s.ErrorIs(controller.UseComparison(promoted.Identity, failedRun, "yandex"), ErrStaleIntent)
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
	s.Equal("en", view.Result.Source)
	s.Equal("ru", view.Result.Target)
	s.Equal("yandex", view.Result.Provider)
	s.True(view.ResultStale)
	s.False(view.CanCopy)
	s.False(view.CanSwap)
	s.Contains(view.Feedback, "Open Translator Settings")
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
	s.NoError(service.SavePreferredLanguages(snapshot.Revision, []string{"ru", "en"}))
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
	changedLanguages := []string{"ru", "en"}
	s.NoError(service.SavePreferredLanguages(afterAuto.Revision, changedLanguages))
	afterLanguages := service.Snapshot()
	s.Equal(before.ProviderRevisions, afterLanguages.ProviderRevisions)
	s.Equal(opening.Choices, controller.View().Choices)
	s.Equal(opening.PreferredLanguages, controller.View().PreferredLanguages)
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
	s.NoError(service.SavePreferredLanguages(current.Revision, opening.PreferredLanguages))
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
	s.NoError(service.SavePreferredLanguages(current.Revision, changedLanguages))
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
	s.Empty(view.Comparison.Items)
	_, err = controller.CopyComparison(comparison.Identity, comparison.Comparison.Run, "yandex")
	s.ErrorIs(err, ErrStaleIntent)
	s.ErrorIs(controller.UseComparison(comparison.Identity, comparison.Comparison.Run, "yandex"), ErrStaleIntent)
	s.ErrorIs(controller.UseComparison(comparison.Identity, comparison.Comparison.Run, "microsoft"), ErrStaleIntent)
	s.True(controller.View().ResultStale)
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
