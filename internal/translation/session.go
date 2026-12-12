package translation

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"runix/internal/translationlanguage"
)

const editDebounce = 700 * time.Millisecond

var nextSession atomic.Uint64

type SessionState string

const (
	Idle             SessionState = "idle"
	Disabled         SessionState = "disabled"
	AwaitingInput    SessionState = "awaiting_input"
	Pending          SessionState = "pending"
	Loading          SessionState = "loading"
	Ready            SessionState = "ready"
	SameLanguage     SessionState = "same_language"
	NoSuitableTarget SessionState = "no_suitable_target"
	Invalid          SessionState = "invalid"
	Failed           SessionState = "error"
)

// SessionChoices are independent session-only source and target modes.
type SessionChoices struct {
	Source        string
	Target        string
	Provider      string
	AutoTranslate bool
}

// SessionIdentity also serves as the typed comparison invalidation generation.
// A captured action must match all fields, including the operation that produced its result.
type SessionIdentity struct{ Session, Revision, Operation uint64 }

type ComparisonView struct {
	Run   uint64
	Items []ComparisonItem
}

type ComparisonItem struct {
	Provider string
	State    SessionState
	Result   Result
	Failure  *Error
}

type comparisonRun struct {
	id        uint64
	request   Request
	grant     *ComparisonGrant
	intent    *Intent
	cancel    context.CancelFunc
	items     []ComparisonItem
	revisions [3]uint64
}

type SessionView struct {
	Identity                     SessionIdentity
	Active                       bool
	Source                       string
	DetectedSource               string
	EffectiveTarget              string
	PreferredLanguages           []string
	Preedit                      bool
	Choices                      SessionChoices
	State                        SessionState
	Result                       Result
	ResultStale                  bool
	ResultPreliminary            bool
	Feedback                     string
	Failure                      *Error
	CanCopy, CanSwap, CanCompare bool
	SwapReason                   string
	Comparison                   ComparisonView
}

// CanCopySource reports whether the open editor has committed text, including whitespace.
func (v *SessionView) CanCopySource() bool { return v.Active && v.Source != "" }

// Session owns no application-wide resources. Close it before closing Service.
// Changes are coalesced wake-ups for in-memory GUI delivery, not debug exports.
// All methods except End and Close are nonblocking with respect to network and persistence IO.
type Session struct {
	mu              sync.Mutex
	service         *Service
	clock           operationClock
	view            SessionView
	policy          Snapshot
	intent          *Intent
	cancel          context.CancelFunc
	tails           map[string]<-chan struct{}
	workers         sync.WaitGroup
	changes         chan struct{}
	stop            chan struct{}
	watchDone       chan struct{}
	unsubscribe     func()
	closed          bool
	comparison      *comparisonRun
	compareCancel   context.CancelFunc
	autoSendBlocked bool
}

func NewSession(service *Service) *Session { return newSession(service, wallClock{}) }

func newSession(service *Service, clock operationClock) *Session {
	changes, unsubscribe := service.Subscribe()
	s := &Session{
		service: service, clock: clock, policy: service.Snapshot(), changes: make(chan struct{}, 1),
		stop: make(chan struct{}), watchDone: make(chan struct{}), unsubscribe: unsubscribe,
		tails: make(map[string]<-chan struct{}),
	}
	go func() {
		defer close(s.watchDone)
		for {
			select {
			case _, ok := <-changes:
				s.mu.Lock()
				if !ok {
					s.invalidateLocked()
					s.view = SessionView{Identity: s.view.Identity, State: Idle}
					s.publishLocked()
					s.mu.Unlock()
					return
				}
				s.refreshLocked()
				s.mu.Unlock()
			case <-s.stop:
				return
			}
		}
	}()
	return s
}

func (s *Session) Changes() <-chan struct{} { return s.changes }

func (s *Session) publishLocked() {
	if s.closed {
		return
	}
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

func (s *Session) invalidateLocked() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.intent != nil {
		s.intent.Cancel()
		s.intent = nil
	}
	s.invalidateComparisonLocked()
	s.view.Identity.Revision++
	s.view.Identity.Operation++
	s.view.DetectedSource, s.view.EffectiveTarget = "", ""
	s.view.ResultStale = s.view.Result.Text != ""
	s.view.Failure = nil
	s.view.Feedback = ""
	s.view.CanCopy, s.view.CanSwap, s.view.CanCompare = false, false, false
}

func (s *Session) refreshLocked() {
	committed := s.service.committed.Load()
	if committed.Revision == s.policy.Revision && committed.CatalogRevision == s.policy.CatalogRevision &&
		maps.Equal(committed.ProviderRevisions, s.policy.ProviderRevisions) {
		return
	}
	previous := s.policy
	policy := s.service.Snapshot()
	catalogChanged := policy.CatalogRevision != previous.CatalogRevision
	providersChanged := !slices.Equal(policy.Settings.EnabledProviders, previous.Settings.EnabledProviders)
	providerChanged := func(id string) bool {
		return policy.ProviderRevisions[id] != previous.ProviderRevisions[id]
	}
	provider := s.view.Choices.Provider
	mainChanged := providerChanged(provider)
	disabledCurrent := s.view.Active && mainChanged &&
		!slices.Contains(policy.Settings.EnabledProviders, provider) &&
		slices.Contains(previous.Settings.EnabledProviders, provider)
	s.policy = policy
	if s.view.Active && disabledCurrent {
		s.invalidateMainLocked()
		s.view.ResultStale = s.view.Result.Text != ""
		s.view.Choices.Provider = policy.Settings.DefaultProvider
		s.view.Failure = nil
		s.view.Feedback = "The selected provider is off. Choose another provider or translate again."
		if policy.Settings.DefaultProvider == "" {
			s.view.Feedback = "No provider is available. Open Translator Settings to enable one."
		}
		s.autoSendBlocked = true
		s.prepareLocked(false)
		s.view.CanCopy, s.view.CanSwap, s.view.CanCompare = false, false, false
	}
	comparisonChanged := false
	if s.view.Active {
		comparisonChanged = s.refreshComparisonProvidersLocked(providerChanged)
		if mainChanged && !disabledCurrent {
			pending := s.view.State == Pending || s.view.State == Loading
			if pending {
				s.invalidateMainLocked()
				s.view.State = AwaitingInput
				s.view.Failure = nil
			} else if s.view.State == Ready {
				s.invalidateMainLocked()
				s.view.ResultStale = s.view.Result.Text != ""
				s.view.State = AwaitingInput
			} else if s.view.State == Disabled && slices.Contains(policy.Settings.EnabledProviders, provider) {
				s.prepareLocked(false)
			}
		}
		if catalogChanged {
			s.refreshCatalogActionsLocked()
		}
	}
	if s.view.Active && (providersChanged || mainChanged || comparisonChanged || catalogChanged) {
		s.publishLocked()
	}
}

func (s *Session) invalidateComparisonLocked() {
	if s.compareCancel != nil {
		s.compareCancel()
		s.compareCancel = nil
	}
	if s.comparison != nil && s.comparison.intent != nil {
		s.comparison.intent.Cancel()
	}
	s.comparison = nil
	s.view.Comparison = ComparisonView{}
}

func (s *Session) invalidateMainLocked() {
	s.invalidateComparisonLocked()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.intent != nil {
		s.intent.Cancel()
		s.intent = nil
	}
	s.view.Identity.Revision++
	s.view.Identity.Operation++
	s.view.DetectedSource, s.view.EffectiveTarget = "", ""
	s.view.Failure = nil
	s.view.CanCopy, s.view.CanSwap, s.view.CanCompare = false, false, false
}

func (s *Session) refreshComparisonProvidersLocked(changed func(string) bool) bool {
	run := s.comparison
	if run == nil {
		return false
	}
	anyChanged := false
	for index := range run.items {
		item := &run.items[index]
		if !changed(item.Provider) {
			continue
		}
		anyChanged = true
		item.State, item.Result, item.Failure = Disabled, Result{}, nil
	}
	if anyChanged {
		s.view.Comparison.Items = slices.Clone(run.items)
	}
	return anyChanged
}

func (s *Session) swapReasonLocked() string {
	if s.view.ResultStale || s.view.ResultPreliminary || s.view.State != Ready {
		return "Translate to get a current result before swapping."
	}
	result := s.view.Result
	if s.view.Preedit || result.Text == "" {
		return "Translate to get a nonempty result before swapping."
	}
	if result.Source == "" || result.Target == "" || result.UnknownSource || result.Identity != s.view.Identity {
		return "The translation direction is unknown, so it cannot be swapped."
	}
	if result.Provider != s.view.Choices.Provider ||
		!slices.Contains(s.policy.Settings.EnabledProviders, result.Provider) {
		return "The translation provider is unavailable for Swap."
	}
	for _, provider := range s.service.Providers() {
		if provider.ID == result.Provider {
			if !provider.Admitted {
				return "The translation provider is unavailable for Swap."
			}
			if !supports(provider, result.Target, result.Source) {
				return "This provider does not support the reverse language pair."
			}
			return ""
		}
	}
	return "The translation provider is unavailable for Swap."
}

func (s *Session) updateSwapLocked() {
	s.view.SwapReason = s.swapReasonLocked()
	s.view.CanSwap = s.view.SwapReason == ""
}

func (s *Session) refreshCatalogActionsLocked() {
	if s.view.ResultStale || s.view.State != Ready || s.view.Result.Text == "" {
		s.view.CanCopy, s.view.CanSwap, s.view.CanCompare = false, false, false
	}
	s.updateSwapLocked()
}

// Open begins a fresh session. It never imports Root Search or clipboard contents.
func (s *Session) Open(initialText string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.invalidateLocked()
	s.policy = s.service.Snapshot()
	settings := s.policy.Settings
	s.autoSendBlocked = false
	s.view = SessionView{
		Active: true, Source: initialText, PreferredLanguages: slices.Clone(settings.PreferredLanguages),
		Identity: SessionIdentity{Session: nextSession.Add(1), Revision: s.view.Identity.Revision},
		Choices: SessionChoices{
			Source: "auto", Target: "automatic",
			Provider: settings.DefaultProvider, AutoTranslate: settings.AutoTranslate,
		},
	}
	s.prepareLocked(true)
	s.publishLocked()
}

// End is the hide/leave boundary: erase held content, cancel and join owned work.
// Nested picker/Actions navigation must not call End or Open.
func (s *Session) End() {
	s.mu.Lock()
	s.invalidateLocked()
	identity := s.view.Identity
	s.view = SessionView{Identity: identity, State: Idle}
	s.publishLocked()
	s.mu.Unlock()
	s.workers.Wait()
}

func (s *Session) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.invalidateLocked()
	s.view = SessionView{State: Idle}
	close(s.stop)
	s.mu.Unlock()
	s.unsubscribe()
	<-s.watchDone
	s.workers.Wait()
	close(s.changes)
}

func (s *Session) View() SessionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	view := s.view
	if view.Failure != nil {
		failure := *view.Failure
		view.Failure = &failure
	}
	view.Comparison.Items = slices.Clone(s.view.Comparison.Items)
	view.PreferredLanguages = slices.Clone(s.view.PreferredLanguages)
	for index := range view.Comparison.Items {
		if view.Comparison.Items[index].Failure != nil {
			failure := *view.Comparison.Items[index].Failure
			view.Comparison.Items[index].Failure = &failure
		}
	}
	return view
}

// Edit receives exact committed text and whether IME composition is active.
// Preedit characters are never part of Source or a provider request.
func (s *Session) Edit(committed string, preedit bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.view.Active || s.closed {
		return
	}
	if s.view.Source == committed && s.view.Preedit == preedit {
		return
	}
	s.invalidateLocked()
	s.view.Source, s.view.Preedit = committed, preedit
	if strings.TrimSpace(committed) == "" {
		s.view.Result, s.view.ResultStale, s.view.ResultPreliminary = Result{}, false, false
		s.view.DetectedSource, s.view.EffectiveTarget = "", ""
	}
	s.autoSendBlocked = false
	s.prepareLocked(true)
	s.publishLocked()
}

func (s *Session) Choose(choices SessionChoices) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.view.Active || s.closed {
		return
	}
	if s.view.Choices == choices {
		if s.autoSendBlocked {
			s.autoSendBlocked = false
			s.prepareLocked(true)
			if s.view.ResultStale {
				s.view.CanCopy, s.view.CanSwap, s.view.CanCompare = false, false, false
			}
			s.publishLocked()
		}
		return
	}
	previous := s.view.Choices
	s.invalidateLocked()
	s.view.Choices = choices
	if previous.Provider != choices.Provider || previous.Source != choices.Source || previous.Target != choices.Target {
		s.autoSendBlocked = false
	}
	s.prepareLocked(true)
	s.publishLocked()
}

func (s *Session) requestLocked() Request {
	c := s.view.Choices
	request := Request{Provider: c.Provider, Text: s.view.Source, Source: c.Source, Target: c.Target}
	if c.Target == "automatic" {
		request.PreferredLanguages = slices.Clone(s.view.PreferredLanguages)
		request.Target = s.view.EffectiveTarget
	}
	return request
}

func (s *Session) prepareLocked(automatic bool) {
	s.view.State = Idle
	s.updateSwapLocked()
	c := s.view.Choices
	var provider Provider
	for _, p := range s.service.Providers() {
		if p.ID == c.Provider {
			provider = p
			break
		}
	}
	if !provider.Admitted {
		if c.Provider == "" {
			s.view.State = Disabled
		} else {
			s.view.State, s.view.Failure = Invalid, &Error{Category: Unavailable}
		}
		return
	}
	if c.Source == "auto" &&
		!slices.ContainsFunc(provider.Capabilities.Targets, provider.Capabilities.SupportsAutoDetectTo) {
		s.view.State, s.view.Failure = Invalid, &Error{Category: Unsupported}
		s.view.Feedback = "This provider cannot detect the source language. Choose a source language."
		return
	}
	if c.Target == "automatic" {
		source := ""
		if c.Source != "auto" {
			source = c.Source
		}
		resolution := translationlanguage.ResolveTarget(s.view.PreferredLanguages, provider.Capabilities, source, "")
		if !resolution.Found {
			s.view.EffectiveTarget = ""
			s.view.State = NoSuitableTarget
			return
		}
		s.view.EffectiveTarget = resolution.Target
	} else {
		s.view.EffectiveTarget = c.Target
	}
	if strings.TrimSpace(s.view.Source) == "" {
		return
	}
	if s.view.Preedit {
		s.view.State = AwaitingInput
		return
	}
	if c.Source != "auto" && provider.Capabilities.SameLanguage(c.Source, s.view.EffectiveTarget) &&
		provider.Capabilities.SupportsSource(c.Source) && provider.Capabilities.SupportsTarget(s.view.EffectiveTarget) {
		s.view.State = SameLanguage
		return
	}
	if !supports(provider, c.Source, s.view.EffectiveTarget) {
		s.view.State, s.view.Failure = Invalid, &Error{Category: Unsupported}
		return
	}
	if err := validateRequest(s.requestLocked(), provider); err != nil {
		s.view.State, s.view.Failure = Invalid, normalizeError(err)
		return
	}
	settings := s.policy.Settings
	if !slices.Contains(settings.EnabledProviders, c.Provider) {
		s.view.State = Disabled
		return
	}
	s.view.State = AwaitingInput
	if automatic && c.AutoTranslate && !s.autoSendBlocked {
		s.launchLocked(editDebounce)
	}
}

func (s *Session) currentLocked(identity SessionIdentity) bool {
	return !s.closed && s.view.Active && s.view.Identity == identity
}

func (s *Session) sameSessionLocked(identity SessionIdentity) bool {
	return !s.closed && s.view.Active && s.view.Identity.Session == identity.Session
}

func (s *Session) TranslateNow(identity SessionIdentity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) {
		return ErrStaleIntent
	}
	if s.view.State == Loading {
		return &Error{Category: Busy}
	}
	if s.view.State != Pending && s.view.State != AwaitingInput && s.view.State != Failed && s.view.State != Ready {
		return &Error{Category: InvalidInput}
	}
	if s.view.Preedit {
		return &Error{Category: InvalidInput}
	}
	s.autoSendBlocked = false
	s.invalidateLocked()
	s.prepareLocked(false)
	if s.view.State != AwaitingInput {
		s.publishLocked()
		return ErrDisabled
	}
	s.launchLocked(0)
	s.publishLocked()
	return nil
}

func (s *Session) launchLocked(delay time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.intent = s.service.NewIntent(ctx)
	intent := s.intent
	s.view.Identity.Operation++
	identity, request := s.view.Identity, s.requestLocked()
	done := make(chan struct{})
	s.view.State = Pending
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		if err := s.clock.Wait(ctx, delay); err != nil {
			return
		}
		// Only active dispatches own a barrier. Cancelled pending edits never chain or send.
		for {
			s.mu.Lock()
			s.refreshLocked()
			if !s.currentLocked(identity) || ctx.Err() != nil {
				s.mu.Unlock()
				return
			}
			previous := s.tails[request.Provider]
			if previous == nil {
				break
			}
			select {
			case <-previous:
				delete(s.tails, request.Provider)
			default:
				s.mu.Unlock()
				select {
				case <-previous:
				case <-ctx.Done():
					return
				}
				continue
			}
			break
		}
		s.tails[request.Provider] = done
		defer close(done)
		s.view.State = Loading
		s.publishLocked()
		s.mu.Unlock()
		result, err := s.service.Translate(intent, request)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.refreshLocked()
		if !s.currentLocked(identity) || ctx.Err() != nil {
			return
		}
		if err != nil {
			if errors.Is(err, ErrDisabled) {
				s.view.State = Disabled
			} else {
				failure := normalizeError(err)
				if failure.Category == Cancelled || errors.Is(err, ErrStaleIntent) {
					s.view.State = AwaitingInput
				} else {
					s.view.State, s.view.Failure = Failed, failure
				}
			}
		} else if result.NoSuitableTarget {
			s.view.State = NoSuitableTarget
			if s.view.Choices.Source == "auto" {
				s.view.DetectedSource = result.Source
			}
			s.view.EffectiveTarget = ""
		} else if result.SameLanguage {
			s.view.State = SameLanguage
			if s.view.Choices.Source == "auto" {
				s.view.DetectedSource = result.Source
			}
			s.view.EffectiveTarget = result.Target
		} else {
			result.Identity = identity
			s.view.State, s.view.Result, s.view.CanCopy = Ready, result, result.Text != ""
			if s.view.Choices.Source == "auto" {
				s.view.DetectedSource = result.Source
			}
			s.view.EffectiveTarget = result.Target
			s.view.ResultStale, s.view.ResultPreliminary, s.view.Feedback = false, false, ""
			s.view.CanCompare = result.Text != "" && result.Source != "" && !result.UnknownSource
			s.updateSwapLocked()
		}
		s.publishLocked()
	}()
}

func (s *Session) CopyTranslation(identity SessionIdentity) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) || !s.view.CanCopy {
		return "", ErrStaleIntent
	}
	return s.view.Result.Text, nil
}

func (s *Session) CopySource(identity SessionIdentity) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) || !s.view.CanCopySource() {
		return "", ErrStaleIntent
	}
	return s.view.Source, nil
}

func (s *Session) Swap(identity SessionIdentity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) || s.swapReasonLocked() != "" {
		return ErrStaleIntent
	}
	result := s.view.Result
	oldSource := s.view.Source
	c := s.view.Choices
	c.Source, c.Target = result.Target, result.Source
	s.invalidateLocked()
	s.view.Choices, s.view.Source = c, result.Text
	s.view.Result = Result{
		Provider: result.Provider, Text: oldSource, Source: result.Target, Target: result.Source,
		Identity: s.view.Identity,
	}
	s.view.ResultStale = true
	s.prepareLocked(true)
	s.view.ResultStale, s.view.ResultPreliminary = true, true
	s.view.CanCopy, s.view.CanSwap, s.view.CanCompare = false, false, false
	s.publishLocked()
	return nil
}

// SaveProviderDefault captures the provider choice and policy revision before asynchronous IO.
func (s *Session) SaveProviderDefault(identity SessionIdentity) <-chan error {
	return s.saveCapturedProviderDefault(identity)
}

func (s *Session) saveCapturedProviderDefault(identity SessionIdentity) <-chan error {
	reply := make(chan error, 1)
	s.mu.Lock()
	s.refreshLocked()
	if !s.currentLocked(identity) {
		s.mu.Unlock()
		reply <- ErrStaleIntent
		return reply
	}
	choices, revision := s.view.Choices, s.policy.Revision
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		reply <- s.service.SaveProviderDefault(revision, choices.Provider)
	}()
	return reply
}

// Clear revalidates the captured action before dropping Source and all current results.
func (s *Session) Clear(identity SessionIdentity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) {
		return ErrStaleIntent
	}
	s.invalidateLocked()
	s.view.Source, s.view.Preedit = "", false
	s.view.Result, s.view.ResultStale, s.view.ResultPreliminary = Result{}, false, false
	s.view.DetectedSource, s.view.EffectiveTarget = "", ""
	s.prepareLocked(false)
	s.publishLocked()
	return nil
}

// ComparisonSnapshot returns the original text with the current known actual pair.
// Its identity is invalidated by edits, policy changes, replacement or session teardown.
func (s *Session) ComparisonSnapshot(identity SessionIdentity) (Request, Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) || !s.view.CanCompare {
		return Request{}, Result{}, ErrStaleIntent
	}
	request := s.requestLocked()
	request.Source, request.Target = s.view.Result.Source, s.view.Result.Target
	request.PreferredLanguages = nil
	return request, s.view.Result, nil
}

var nextComparison atomic.Uint64

// ComparisonChoices returns eligible additional providers in registry order.
func (s *Session) ComparisonChoices(identity SessionIdentity) []Provider {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) || !s.view.CanCompare || s.view.State != Ready {
		return nil
	}
	source, target := s.view.Result.Source, s.view.Result.Target
	choices := make([]Provider, 0, 2)
	for _, provider := range s.service.Providers() {
		if !provider.Admitted || provider.ID == s.view.Choices.Provider ||
			!slices.Contains(s.policy.Settings.EnabledProviders, provider.ID) || !supports(provider, source, target) {
			continue
		}
		choices = append(choices, provider)
	}
	return choices
}

// BeginComparison captures and starts one explicit known-pair comparison run.
func (s *Session) BeginComparison(identity SessionIdentity, recipients []string) <-chan error {
	reply := make(chan error, 1)
	s.mu.Lock()
	s.refreshLocked()
	if !s.currentLocked(identity) || !s.view.CanCompare || s.view.State != Ready {
		s.mu.Unlock()
		reply <- ErrStaleIntent
		return reply
	}
	if len(recipients) == 0 || len(recipients) > 2 || hasDuplicates(recipients) {
		s.mu.Unlock()
		reply <- &Error{Category: InvalidInput}
		return reply
	}
	ordered := make([]string, 0, len(recipients))
	for _, provider := range s.comparisonChoicesLocked() {
		if slices.Contains(recipients, provider.ID) {
			ordered = append(ordered, provider.ID)
		}
	}
	if len(ordered) != len(recipients) {
		s.mu.Unlock()
		reply <- &Error{Category: InvalidInput}
		return reply
	}
	request := s.requestLocked()
	request.Source, request.Target = s.view.Result.Source, s.view.Result.Target
	request.PreferredLanguages = nil
	if s.comparison != nil {
		s.comparison.cancel()
		s.comparison.intent.Cancel()
		s.view.Comparison = ComparisonView{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	intent := s.service.NewIntent(ctx)
	run := &comparisonRun{id: nextComparison.Add(1), request: request, intent: intent, cancel: cancel}
	run.revisions[0] = s.policy.ProviderRevisions[request.Provider]
	for index, provider := range ordered {
		run.revisions[index+1] = s.policy.ProviderRevisions[provider]
	}
	s.comparison, s.compareCancel = run, cancel
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		grant, err := s.service.NewComparison(intent, ordered, request)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.refreshLocked()
		if !s.sameSessionLocked(identity) || s.comparison != run || ctx.Err() != nil {
			reply <- ErrStaleIntent
			return
		}
		if err != nil {
			cancel()
			intent.Cancel()
			s.comparison, s.compareCancel = nil, nil
			s.publishLocked()
			reply <- err
			return
		}
		run.grant = grant
		run.items = make([]ComparisonItem, 1, len(ordered)+1)
		base := ComparisonItem{Provider: request.Provider, State: Ready, Result: s.view.Result}
		if s.policy.ProviderRevisions[request.Provider] != run.revisions[0] {
			base.State, base.Result = Disabled, Result{}
		}
		run.items[0] = base
		for index, provider := range ordered {
			item := ComparisonItem{Provider: provider, State: Pending}
			if s.policy.ProviderRevisions[provider] != run.revisions[index+1] ||
				!slices.Contains(s.policy.Settings.EnabledProviders, provider) {
				item.State = Disabled
			}
			run.items = append(run.items, item)
		}
		s.view.Comparison = ComparisonView{Run: run.id, Items: slices.Clone(run.items)}
		s.startComparisonItemsLocked(run, false, nil)
		s.publishLocked()
		reply <- nil
	}()
	return reply
}

func hasDuplicates(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}

func (s *Session) comparisonChoicesLocked() []Provider {
	if !s.view.CanCompare || s.view.State != Ready {
		return nil
	}
	source, target := s.view.Result.Source, s.view.Result.Target
	choices := make([]Provider, 0, 2)
	for _, provider := range s.service.Providers() {
		if provider.Admitted && provider.ID != s.view.Choices.Provider &&
			slices.Contains(s.policy.Settings.EnabledProviders, provider.ID) && supports(provider, source, target) {
			choices = append(choices, provider)
		}
	}
	return choices
}

func (s *Session) startComparisonItemsLocked(run *comparisonRun, retry bool, selected []int) {
	if len(selected) == 0 && !retry {
		for index := 1; index < len(run.items); index++ {
			selected = append(selected, index)
		}
	}
	identity, runID := s.view.Identity, run.id
	workers := min(2, len(selected))
	for worker := 0; worker < workers; worker++ {
		indices := make([]int, 0, (len(selected)+workers-1)/workers)
		for position := worker; position < len(selected); position += workers {
			indices = append(indices, selected[position])
		}
		s.workers.Add(1)
		go func(indices []int) {
			defer s.workers.Done()
			for _, index := range indices {
				s.mu.Lock()
				if index >= len(run.items) || run.items[index].State == Disabled {
					s.mu.Unlock()
					continue
				}
				item := run.items[index]
				request := run.request
				request.Provider = item.Provider
				revision := run.revisions[index]
				s.mu.Unlock()
				var result Result
				var err error
				if retry {
					result, err = s.service.RetryComparison(run.intent, run.grant, request)
				} else {
					result, err = s.service.TranslateComparison(run.intent, run.grant, request)
				}
				s.mu.Lock()
				s.refreshLocked()
				if s.sameSessionLocked(identity) && s.comparison == run && s.view.Comparison.Run == runID &&
					index < len(run.items) && run.items[index].Provider == item.Provider &&
					run.items[index].State != Disabled && s.policy.ProviderRevisions[item.Provider] == revision {
					if err != nil {
						failure := normalizeError(err)
						if failure.Category == Cancelled {
							run.items[index].State = Failed
						} else {
							run.items[index].State, run.items[index].Failure = Failed, failure
						}
					} else {
						result.Identity = identity
						result.Identity.Operation += runID
						run.items[index].State, run.items[index].Result, run.items[index].Failure = Ready, result, nil
					}
					s.view.Comparison.Items = slices.Clone(run.items)
					s.publishLocked()
				}
				s.mu.Unlock()
			}
		}(indices)
	}
}

func (s *Session) comparisonItemLocked(run uint64, provider string) (int, error) {
	if s.comparison == nil || s.view.Comparison.Run != run {
		return -1, ErrStaleIntent
	}
	for index := range s.comparison.items {
		if s.comparison.items[index].Provider == provider {
			return index, nil
		}
	}
	return -1, ErrStaleIntent
}

func (s *Session) CopyComparison(identity SessionIdentity, run uint64, provider string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.sameSessionLocked(identity) {
		return "", ErrStaleIntent
	}
	index, err := s.comparisonItemLocked(run, provider)
	if err != nil || s.comparison.items[index].State != Ready || s.comparison.items[index].Result.Text == "" {
		return "", ErrStaleIntent
	}
	return s.comparison.items[index].Result.Text, nil
}

func (s *Session) UseComparison(identity SessionIdentity, run uint64, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.sameSessionLocked(identity) || s.comparison == nil || s.view.Comparison.Run != run {
		return ErrStaleIntent
	}
	index, err := s.comparisonItemLocked(run, provider)
	if err != nil || s.comparison.items[index].State != Ready {
		return ErrStaleIntent
	}
	result := s.comparison.items[index].Result
	s.view.Identity = result.Identity
	s.view.Choices.Provider = provider
	s.view.Result = result
	s.view.DetectedSource = ""
	if s.view.Choices.Source == "auto" {
		s.view.DetectedSource = result.Source
	}
	s.view.EffectiveTarget = result.Target
	s.view.ResultStale, s.view.ResultPreliminary, s.view.Feedback = false, false, ""
	s.autoSendBlocked = false
	s.view.State, s.view.Failure = Ready, nil
	s.view.CanCopy, s.view.CanCompare = true, result.Text != "" && result.Source != "" && !result.UnknownSource
	s.updateSwapLocked()
	s.publishLocked()
	return nil
}

func (s *Session) RetryComparison(identity SessionIdentity, run uint64, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.sameSessionLocked(identity) || s.comparison == nil || s.view.Comparison.Run != run {
		return ErrStaleIntent
	}
	index, err := s.comparisonItemLocked(run, provider)
	if err != nil || index == 0 || s.comparison.items[index].State != Failed ||
		s.comparison.items[index].Failure == nil {
		return ErrStaleIntent
	}
	s.comparison.items[index].State, s.comparison.items[index].Failure = Pending, nil
	s.view.Comparison.Items = slices.Clone(s.comparison.items)
	s.startComparisonItemsLocked(s.comparison, true, []int{index})
	s.publishLocked()
	return nil
}
