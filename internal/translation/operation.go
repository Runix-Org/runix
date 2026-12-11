package translation

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"runix/internal/networksettings"
	"runix/internal/translationlanguage"
)

const (
	operationTimeout = 12 * time.Second
	operationSpacing = time.Second
	defaultCooldown  = 30 * time.Second
)

type operationClock interface {
	Now() time.Time
	Wait(context.Context, time.Duration) error
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }
func (wallClock) Wait(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type providerState struct {
	metadata       Provider
	adapter        adapter
	active         bool
	next, cooldown time.Time
}

// Engine is an application-lifetime owner shared by ordinary and comparison operations.
// The service layer checks committed policy before each dispatch.
type Engine struct {
	mu        sync.Mutex
	providers map[string]*providerState
	clock     operationClock
	lifetime  context.Context
	cancel    context.CancelFunc
	workers   sync.WaitGroup
	closeOnce sync.Once
	cleanup   func()
	closed    bool
}

func NewEngine(network *networksettings.Manager) (*Engine, error) {
	if network == nil {
		return nil, &Error{Category: Unavailable}
	}
	adapters := make(map[string]adapter)
	for _, provider := range Providers() {
		adapters[provider.ID] = &routedAdapter{provider: provider, network: network}
	}
	engine := newEngine(adapters, wallClock{})
	engine.cleanup = func() {
		for _, a := range adapters {
			if routed, ok := a.(*routedAdapter); ok {
				routed.invalidate()
			}
		}
	}
	return engine, nil
}

func newEngine(adapters map[string]adapter, clock operationClock) *Engine {
	if clock == nil {
		clock = wallClock{}
	}
	lifetime, cancel := context.WithCancel(context.Background())
	engine := &Engine{
		providers: make(map[string]*providerState), clock: clock,
		lifetime: lifetime, cancel: cancel,
	}
	for _, metadata := range Providers() {
		engine.providers[metadata.ID] = &providerState{metadata: metadata, adapter: adapters[metadata.ID]}
	}
	return engine
}

// Close cancels waiting/active operations and joins them before releasing owned transports.
func (e *Engine) Close() {
	e.closeOnce.Do(func() {
		e.mu.Lock()
		e.closed = true
		e.cancel()
		e.mu.Unlock()
		e.workers.Wait()
		if e.cleanup != nil {
			e.cleanup()
		}
	})
}

// Translate executes one immutable intent; active providers reject additional work rather
// than queue obsolete edits. Callers must still guard their own session/revision on delivery.
func (e *Engine) Translate(ctx context.Context, request Request) (Result, error) {
	return e.translate(ctx, request, nil)
}

// dispatch revalidates product policy after admission waits and before each corrective send.
func (e *Engine) translate(ctx context.Context, request Request, dispatch func() error) (Result, error) {
	request.Source = normalizeLanguage(request.Source)
	request.Target = normalizeLanguage(request.Target)
	request.ReverseTarget = normalizeLanguage(request.ReverseTarget)
	e.mu.Lock()
	state := e.providers[request.Provider]
	if e.closed {
		e.mu.Unlock()
		return Result{}, &Error{Category: Cancelled}
	}
	if state == nil || !state.metadata.Admitted || state.adapter == nil {
		e.mu.Unlock()
		return Result{}, &Error{Category: Unavailable}
	}
	metadata := state.metadata
	e.mu.Unlock()
	if err := validateRequest(request, metadata); err != nil {
		return Result{}, err
	}
	if ctx.Err() != nil {
		return Result{}, normalizeError(ctx.Err())
	}
	if request.Source != "auto" && metadata.Capabilities.SameLanguage(request.Source, request.Target) {
		return Result{
			Provider: request.Provider, Source: request.Source, Target: request.Target, SameLanguage: true,
		}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	stop := context.AfterFunc(e.lifetime, cancel)
	defer stop()
	if err := e.admit(ctx, state); err != nil {
		return Result{}, err
	}
	defer e.release(state)
	if dispatch != nil {
		if err := dispatch(); err != nil {
			return Result{}, err
		}
	}
	capabilities, err := e.currentCapabilities(request)
	if err != nil {
		return Result{}, err
	}
	metadata.Capabilities = capabilities
	ctx = context.WithValue(ctx, capabilityContextKey{}, capabilities)
	item, err := state.adapter.translate(ctx, request.Source, request.Target, request.Text)
	if err != nil {
		return Result{}, e.failure(ctx, state, err)
	}
	if ctx.Err() != nil {
		return Result{}, normalizeError(ctx.Err())
	}
	result, err := resolve(request, item, metadata)
	if err != nil {
		return Result{}, err
	}
	if !result.Reversed {
		return result, nil
	}
	// An Auto echo is never published. The sole correction keeps the original text,
	// provider, admission slot and deadline, and uses the known source explicitly.
	if !supports(metadata, result.Source, result.Target) {
		return Result{}, &Error{Category: Unsupported}
	}
	if dispatch != nil {
		if dispatchErr := dispatch(); dispatchErr != nil {
			return Result{}, dispatchErr
		}
	}
	correction := request
	correction.Source, correction.Target = result.Source, result.Target
	correction.AutoReverse = false
	capabilities, err = e.currentCapabilities(correction)
	if err != nil {
		return Result{}, err
	}
	metadata.Capabilities = capabilities
	ctx = context.WithValue(ctx, capabilityContextKey{}, capabilities)
	corrected, err := state.adapter.translate(ctx, result.Source, result.Target, request.Text)
	if err != nil {
		return Result{}, e.failure(ctx, state, err)
	}
	if ctx.Err() != nil {
		return Result{}, normalizeError(ctx.Err())
	}
	validated, validationErr := resolve(correction, corrected, metadata)
	if validationErr != nil {
		return Result{}, validationErr
	}
	result.Text = validated.Text
	return result, nil
}

func (e *Engine) currentCapabilities(request Request) (translationlanguage.Capabilities, error) {
	e.mu.Lock()
	metadata := e.providers[request.Provider].metadata
	e.mu.Unlock()
	if err := validateRequest(request, metadata); err != nil {
		return translationlanguage.Capabilities{}, err
	}
	return metadata.Capabilities, nil
}

func normalizeLanguage(code string) string {
	if canonical := translationlanguage.Canonical(code); canonical != "" {
		return canonical
	}
	return strings.ToLower(strings.TrimSpace(code))
}

func validateRequest(request Request, provider Provider) error {
	if !utf8.ValidString(request.Text) || strings.TrimSpace(request.Text) == "" {
		return &Error{Category: InvalidInput}
	}
	if provider.MaxUTF16Units > 0 {
		units := 0
		for _, r := range request.Text {
			units++
			if r > 0xffff {
				units++
			}
		}
		if units > provider.MaxUTF16Units {
			return &Error{Category: TooLong}
		}
	}
	if len(request.Text) > provider.MaxBytes || utf8.RuneCountInString(request.Text) > provider.MaxCodePoints {
		return &Error{Category: TooLong}
	}
	if request.Source == "auto" && request.AutoReverse &&
		(request.Target == request.ReverseTarget || !supports(provider, "auto", request.ReverseTarget)) {
		return &Error{Category: Unsupported}
	}
	if request.Source != "auto" && provider.Capabilities.SameLanguage(request.Source, request.Target) &&
		provider.Capabilities.SupportsSource(request.Source) && provider.Capabilities.SupportsTarget(request.Target) {
		return nil
	}
	if !supports(provider, request.Source, request.Target) {
		return &Error{Category: Unsupported}
	}
	return nil
}

func resolve(request Request, item exchange, provider Provider) (Result, error) {
	if !utf8.ValidString(item.Text) || strings.TrimSpace(item.Text) == "" {
		return Result{}, &Error{Category: InvalidResponse}
	}
	capabilities := provider.Capabilities
	if item.Target != "" {
		target := capabilities.NormalizeTarget(item.Target)
		if target == "" || capabilities.TargetCode(target) != capabilities.TargetCode(request.Target) {
			return Result{}, &Error{Category: InvalidResponse}
		}
	}
	source := capabilities.NormalizeSource(item.Source)
	if source == "" {
		source = translationlanguage.Canonical(item.Source)
	}
	if request.Source != "auto" && source != "" &&
		!capabilities.MatchesSource(request.Source, source) {
		return Result{}, &Error{Category: InvalidResponse}
	}
	result := Result{
		Provider: request.Provider, Text: item.Text, Source: source, Target: request.Target,
		UnknownSource: source == "", UnchangedWarning: source == "" && item.Text == request.Text,
	}
	if source != "" && capabilities.SameLanguage(source, request.Target) {
		result.Text = ""
		if request.Source != "auto" || !request.AutoReverse {
			result.SameLanguage = true
		} else {
			result.Target = request.ReverseTarget
			result.Reversed = true
		}
	}
	return result, nil
}

func (e *Engine) admit(ctx context.Context, state *providerState) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return &Error{Category: Cancelled}
	}
	if err := ctx.Err(); err != nil {
		e.mu.Unlock()
		return normalizeError(err)
	}
	if state.active {
		e.mu.Unlock()
		return &Error{Category: Busy}
	}
	now := e.clock.Now()
	if remaining := state.cooldown.Sub(now); remaining > 0 {
		e.mu.Unlock()
		return &Error{Category: RateLimited, RetryAfter: remaining}
	}
	delay := state.next.Sub(now)
	if delay < 0 {
		delay = 0
	}
	state.active = true
	e.workers.Add(1)
	e.mu.Unlock()
	if err := e.clock.Wait(ctx, delay); err != nil {
		e.release(state)
		return normalizeError(err)
	}
	if ctx.Err() != nil {
		e.release(state)
		return normalizeError(ctx.Err())
	}
	e.mu.Lock()
	state.next = e.clock.Now().Add(operationSpacing)
	e.mu.Unlock()
	return nil
}

func (e *Engine) release(state *providerState) {
	e.mu.Lock()
	state.active = false
	e.mu.Unlock()
	e.workers.Done()
}

func (e *Engine) failure(ctx context.Context, state *providerState, err error) error {
	if ctx.Err() != nil {
		return normalizeError(ctx.Err())
	}
	safe := normalizeError(err)
	if safe.Category == RateLimited {
		if safe.RetryAfter <= 0 {
			safe.RetryAfter = defaultCooldown
		}
		e.mu.Lock()
		state.cooldown = e.clock.Now().Add(safe.RetryAfter)
		e.mu.Unlock()
	}
	return safe
}

func normalizeError(err error) *Error {
	if errors.Is(err, context.Canceled) {
		return &Error{Category: Cancelled}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Category: Timeout}
	}
	var safe *Error
	if errors.As(err, &safe) {
		return &Error{Category: safe.Category, RetryAfter: safe.RetryAfter}
	}
	return &Error{Category: Network}
}
