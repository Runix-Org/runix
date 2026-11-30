package translation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"runix/internal/confirmation"
)

const editDebounce = 700 * time.Millisecond

var nextSession atomic.Uint64

type SessionState string

const (
	Idle            SessionState = "idle"
	ConsentRequired SessionState = "consent_required"
	AwaitingInput   SessionState = "awaiting_input"
	Pending         SessionState = "pending"
	Loading         SessionState = "loading"
	Ready           SessionState = "ready"
	SameLanguage    SessionState = "same_language"
	Invalid         SessionState = "invalid"
	Failed          SessionState = "error"
)

// SessionChoices are session-only preferences, never detected or effective languages.
type SessionChoices struct {
	LanguageDefaults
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
	id      uint64
	request Request
	grant   *ComparisonGrant
	intent  *Intent
	cancel  context.CancelFunc
	items   []ComparisonItem
}

type SessionView struct {
	Identity                     SessionIdentity
	Active                       bool
	Source                       string
	Preedit                      bool
	Choices                      SessionChoices
	State                        SessionState
	Result                       Result
	Failure                      *Error
	CanCopy, CanSwap, CanCompare bool
	SwapReason                   string
	Comparison                   ComparisonView
}

// SessionConsent retains the original recipient and content-free action identity.
// Present Notice using its own Context; never substitute a current session context.
type SessionConsent struct {
	Notice   *Consent
	identity SessionIdentity
}

type ConsentReply struct {
	Consent *SessionConsent
	Err     error
}

// Session owns no application-wide resources. Close it before closing Service.
// Changes are coalesced wake-ups for in-memory GUI delivery, not debug exports.
// All methods except End and Close are nonblocking with respect to network and persistence IO.
type Session struct {
	mu            sync.Mutex
	service       *Service
	clock         operationClock
	view          SessionView
	policy        Snapshot
	intent        *Intent
	cancel        context.CancelFunc
	tails         map[string]<-chan struct{}
	workers       sync.WaitGroup
	changes       chan struct{}
	stop          chan struct{}
	watchDone     chan struct{}
	unsubscribe   func()
	closed        bool
	resolving     bool
	comparison    *comparisonRun
	compareCancel context.CancelFunc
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
	if s.compareCancel != nil {
		s.compareCancel()
		s.compareCancel = nil
	}
	if s.comparison != nil && s.comparison.intent != nil {
		s.comparison.intent.Cancel()
	}
	s.comparison = nil
	s.view.Comparison = ComparisonView{}
	s.view.Identity.Revision++
	s.view.Identity.Operation++
	s.view.Result = Result{}
	s.view.Failure = nil
	s.view.CanCopy, s.view.CanSwap, s.view.CanCompare = false, false, false
	s.resolving = false
}

func (s *Session) refreshLocked() {
	if s.service.committed.Load().Revision == s.policy.Revision || s.resolving {
		return
	}
	policy := s.service.Snapshot()
	s.policy = policy
	if s.view.Active {
		s.invalidateLocked()
		s.prepareLocked(false)
		s.publishLocked()
	}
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
	s.view = SessionView{
		Active: true, Source: initialText,
		Identity: SessionIdentity{Session: nextSession.Add(1), Revision: s.view.Identity.Revision},
		Choices: SessionChoices{
			LanguageDefaults: settings.LanguageDefaults,
			Provider:         settings.DefaultProvider, AutoTranslate: settings.AutoTranslate,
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
	view.Comparison.Items = slices.Clone(view.Comparison.Items)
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
	s.prepareLocked(true)
	s.publishLocked()
}

func (s *Session) Choose(choices SessionChoices) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.view.Active || s.closed || s.view.Choices == choices {
		return
	}
	s.invalidateLocked()
	s.view.Choices = choices
	s.prepareLocked(true)
	s.publishLocked()
}

func (s *Session) requestLocked() Request {
	c := s.view.Choices
	return Request{
		Provider: c.Provider, Text: s.view.Source, Source: c.Source, Target: c.Target,
		ReverseTarget: c.ReverseTarget, AutoReverse: c.AutoReverse,
	}
}

func (s *Session) prepareLocked(automatic bool) {
	s.view.State = Idle
	s.view.SwapReason = "Choose two different explicit languages to swap."
	c := s.view.Choices
	var provider Provider
	for _, p := range Providers() {
		if p.ID == c.Provider {
			provider = p
			break
		}
	}
	s.view.CanSwap = !s.view.Preedit && provider.Admitted && c.Source != "auto" && c.Source != c.Target &&
		supports(provider, c.Source, c.Target) && supports(provider, c.Target, c.Source)
	if s.view.CanSwap {
		s.view.SwapReason = ""
	}
	if strings.TrimSpace(s.view.Source) == "" {
		return
	}
	if s.view.Preedit {
		s.view.CanSwap = false
		s.view.State = AwaitingInput
		return
	}
	if !provider.Admitted {
		s.view.State, s.view.Failure = Invalid, &Error{Category: Unavailable}
		return
	}
	if err := validateRequest(s.requestLocked(), provider); err != nil {
		s.view.State, s.view.Failure = Invalid, normalizeError(err)
		return
	}
	if c.Source != "auto" && c.Source == c.Target {
		s.view.State = SameLanguage
		return
	}
	settings := s.policy.Settings
	if !settings.CloudEnabled || settings.CloudConsentVersion != CloudNoticeVersion ||
		!slices.Contains(settings.EnabledProviders, c.Provider) ||
		settings.AcceptedProviderNotices[c.Provider] != provider.NoticeVersion {
		s.view.State = ConsentRequired
		return
	}
	s.view.State = AwaitingInput
	if automatic && c.AutoTranslate {
		s.launchLocked(editDebounce)
	}
}

func (s *Session) currentLocked(identity SessionIdentity) bool {
	return !s.closed && s.view.Active && s.view.Identity == identity
}

func (s *Session) TranslateNow(identity SessionIdentity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) {
		return ErrStaleIntent
	}
	if s.view.State == Loading || s.resolving {
		return &Error{Category: Busy}
	}
	if s.view.State != Pending && s.view.State != AwaitingInput && s.view.State != Failed {
		return &Error{Category: InvalidInput}
	}
	if s.view.Preedit {
		return &Error{Category: InvalidInput}
	}
	s.invalidateLocked()
	s.prepareLocked(false)
	if s.view.State != AwaitingInput {
		s.publishLocked()
		return ErrConsent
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
			if errors.Is(err, ErrConsent) {
				s.view.State = ConsentRequired
			} else {
				failure := normalizeError(err)
				if failure.Category == Cancelled || errors.Is(err, ErrStaleIntent) {
					s.view.State = AwaitingInput
				} else {
					s.view.State, s.view.Failure = Failed, failure
				}
			}
		} else if result.SameLanguage {
			s.view.State = SameLanguage
		} else {
			s.view.State, s.view.Result, s.view.CanCopy = Ready, result, true
			s.view.CanCompare = result.Source != "" && !result.UnknownSource
			s.view.CanSwap = s.view.CanCompare
			if s.view.CanSwap {
				s.view.SwapReason = ""
			}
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
	if !s.currentLocked(identity) {
		return "", ErrStaleIntent
	}
	return s.view.Source, nil
}

func (s *Session) Swap(identity SessionIdentity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) || !s.view.CanSwap {
		return ErrStaleIntent
	}
	c, text := s.view.Choices, s.view.Source
	oldTarget := c.Target
	if s.view.State == Ready {
		c.Source, c.Target, text = s.view.Result.Target, s.view.Result.Source, s.view.Result.Text
	} else {
		c.Source, c.Target = c.Target, c.Source
	}
	if c.Target == c.ReverseTarget {
		c.ReverseTarget = oldTarget
	}
	s.invalidateLocked()
	s.view.Choices, s.view.Source = c, text
	s.prepareLocked(true)
	s.publishLocked()
	return nil
}

// BeginConsent performs facade work off the UI thread, retaining its captured identity.
func (s *Session) BeginConsent(identity SessionIdentity) <-chan ConsentReply {
	reply := make(chan ConsentReply, 1)
	s.mu.Lock()
	s.refreshLocked()
	if !s.currentLocked(identity) || s.view.State != ConsentRequired || s.resolving {
		s.mu.Unlock()
		reply <- ConsentReply{Err: ErrStaleIntent}
		return reply
	}
	if s.intent != nil {
		s.intent.Cancel()
	}
	s.intent = s.service.NewIntent(context.Background())
	intent, provider := s.intent, s.view.Choices.Provider
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		notice, err := s.service.RequireConsent(intent, []string{provider}, false)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.refreshLocked()
		if !s.currentLocked(identity) || s.intent != intent {
			reply <- ConsentReply{Err: ErrStaleIntent}
			return
		}
		if err != nil {
			reply <- ConsentReply{Err: err}
			return
		}
		reply <- ConsentReply{Consent: &SessionConsent{Notice: notice, identity: identity}}
	}()
	return reply
}

func (s *Session) ResolveConsent(consent *SessionConsent, outcome confirmation.Outcome) <-chan error {
	reply := make(chan error, 1)
	s.mu.Lock()
	s.refreshLocked()
	if consent == nil || !s.currentLocked(consent.identity) || consent.Notice == nil ||
		consent.Notice.intent != s.intent || s.resolving {
		s.mu.Unlock()
		reply <- ErrStaleIntent
		return reply
	}
	s.resolving = true
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		_, err := s.service.Resolve(consent.Notice, outcome)
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.currentLocked(consent.identity) {
			reply <- ErrStaleIntent
			return
		}
		s.resolving = false
		if err == nil {
			s.policy = s.service.Snapshot()
			s.invalidateLocked()
			s.prepareLocked(false)
			// Confirmation completes an explicit translation action even with Auto Translate off.
			if s.view.State == AwaitingInput {
				s.launchLocked(0)
			}
		}
		s.publishLocked()
		reply <- err
	}()
	return reply
}

// SaveProviderDefault captures the provider choice and policy revision before asynchronous IO.
func (s *Session) SaveProviderDefault(identity SessionIdentity) <-chan error {
	return s.saveCapturedDefaults(identity, true)
}

// SaveLanguageDefaults captures preferred language choices, not actual result directions.
func (s *Session) SaveLanguageDefaults(identity SessionIdentity) <-chan error {
	return s.saveCapturedDefaults(identity, false)
}

func (s *Session) saveCapturedDefaults(identity SessionIdentity, provider bool) <-chan error {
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
		if provider {
			reply <- s.service.SaveProviderDefault(revision, choices.Provider)
			return
		}
		reply <- s.service.SaveLanguageDefaults(revision, choices.LanguageDefaults)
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
	request.Source, request.Target, request.AutoReverse = s.view.Result.Source, s.view.Result.Target, false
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
	for _, provider := range Providers() {
		if !provider.Admitted || provider.ID == s.view.Choices.Provider ||
			!slices.Contains(s.policy.Settings.EnabledProviders, provider.ID) || !supports(provider, source, target) {
			continue
		}
		choices = append(choices, provider)
	}
	return choices
}

// BeginComparison captures a known Ready result and prepares explicit recipient consent.
func (s *Session) BeginComparison(identity SessionIdentity, recipients []string) <-chan ConsentReply {
	reply := make(chan ConsentReply, 1)
	s.mu.Lock()
	s.refreshLocked()
	if !s.currentLocked(identity) || !s.view.CanCompare || s.view.State != Ready || s.resolving {
		s.mu.Unlock()
		reply <- ConsentReply{Err: ErrStaleIntent}
		return reply
	}
	eligible := s.comparisonChoicesLocked()
	if len(recipients) == 0 || len(recipients) > 2 {
		s.mu.Unlock()
		reply <- ConsentReply{Err: &Error{Category: InvalidInput}}
		return reply
	}
	ordered := make([]string, 0, len(recipients))
	for _, provider := range eligible {
		if slices.Contains(recipients, provider.ID) {
			ordered = append(ordered, provider.ID)
		}
	}
	if len(ordered) != len(recipients) || hasDuplicates(recipients) {
		s.mu.Unlock()
		reply <- ConsentReply{Err: &Error{Category: InvalidInput}}
		return reply
	}
	request := s.requestLocked()
	request.Source, request.Target, request.AutoReverse = s.view.Result.Source, s.view.Result.Target, false
	if s.comparison != nil {
		s.comparison.cancel()
		s.comparison.intent.Cancel()
		s.comparison = nil
		s.compareCancel = nil
		s.view.Comparison = ComparisonView{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	intent := s.service.NewIntent(ctx)
	s.comparison = &comparisonRun{id: nextComparison.Add(1), request: request, intent: intent, cancel: cancel}
	s.compareCancel = cancel
	run := s.comparison
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		consent, err := s.service.RequireComparisonConsent(intent, ordered, request)
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.currentLocked(identity) || s.comparison != run || ctx.Err() != nil {
			reply <- ConsentReply{Err: ErrStaleIntent}
			return
		}
		if err != nil {
			reply <- ConsentReply{Err: err}
			return
		}
		reply <- ConsentReply{Consent: &SessionConsent{Notice: consent, identity: identity}}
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
	for _, provider := range Providers() {
		if provider.Admitted && provider.ID != s.view.Choices.Provider &&
			slices.Contains(s.policy.Settings.EnabledProviders, provider.ID) && supports(provider, source, target) {
			choices = append(choices, provider)
		}
	}
	return choices
}

// ResolveComparison dispatches only after an explicit current confirmation.
func (s *Session) ResolveComparison(consent *SessionConsent, outcome confirmation.Outcome) <-chan error {
	reply := make(chan error, 1)
	s.mu.Lock()
	s.refreshLocked()
	if consent == nil || !s.currentLocked(consent.identity) || consent.Notice == nil ||
		!consent.Notice.comparison || s.comparison == nil ||
		consent.Notice.intent != s.comparison.intent || s.resolving {
		s.mu.Unlock()
		reply <- ErrStaleIntent
		return reply
	}
	s.resolving = true
	run := s.comparison
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		grant, err := s.service.Resolve(consent.Notice, outcome)
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.currentLocked(consent.identity) || s.comparison != run {
			reply <- ErrStaleIntent
			return
		}
		s.resolving = false
		if err != nil {
			if errors.Is(err, ErrConsent) {
				run.cancel()
				s.comparison = nil
				s.compareCancel = nil
				s.view.Comparison = ComparisonView{}
			}
			reply <- err
			s.publishLocked()
			return
		}
		s.policy = s.service.Snapshot()
		recipients := make([]string, 0, len(consent.Notice.providers))
		for _, provider := range consent.Notice.providers {
			recipients = append(recipients, provider.ID)
		}
		run.grant = grant
		run.items = []ComparisonItem{{Provider: run.request.Provider, State: Ready, Result: s.view.Result}}
		for _, provider := range recipients {
			run.items = append(run.items, ComparisonItem{Provider: provider, State: Pending})
		}
		s.view.Comparison = ComparisonView{Run: run.id, Items: slices.Clone(run.items)}
		s.startComparisonItemsLocked(run, false, nil)
		s.publishLocked()
		reply <- nil
	}()
	return reply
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
				item := run.items[index]
				request := run.request
				request.Provider = item.Provider
				var result Result
				var err error
				if retry {
					result, err = s.service.RetryComparison(run.intent, run.grant, request)
				} else {
					result, err = s.service.TranslateComparison(run.intent, run.grant, request)
				}
				s.mu.Lock()
				if s.currentLocked(identity) && s.comparison == run && s.view.Comparison.Run == runID {
					if err != nil {
						failure := normalizeError(err)
						if failure.Category == Cancelled {
							run.items[index].State = Failed
						} else {
							run.items[index].State, run.items[index].Failure = Failed, failure
						}
					} else {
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
	if !s.currentLocked(identity) {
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
	if !s.currentLocked(identity) || s.comparison == nil || s.view.Comparison.Run != run {
		return ErrStaleIntent
	}
	index, err := s.comparisonItemLocked(run, provider)
	if err != nil || s.comparison.items[index].State != Ready {
		return ErrStaleIntent
	}
	result := s.comparison.items[index].Result
	s.view.Choices.Provider = provider
	s.view.Result = result
	s.view.State, s.view.Failure = Ready, nil
	s.view.CanCopy, s.view.CanCompare = true, result.Source != "" && !result.UnknownSource
	s.view.CanSwap = s.view.CanCompare
	s.view.SwapReason = ""
	s.publishLocked()
	return nil
}

func (s *Session) RetryComparison(identity SessionIdentity, run uint64, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refreshLocked()
	if !s.currentLocked(identity) || s.comparison == nil || s.view.Comparison.Run != run || s.resolving {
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
