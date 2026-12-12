// Package confirmation owns transient decisions, independently of presentation and business operations.
package confirmation

import (
	"context"
	"errors"
	"strings"
	"sync"
)

type Kind uint8

const (
	Default Kind = iota
	Warning
	Destructive
)

type Action uint8

const (
	CancelAction Action = iota
	ConfirmAction
)

// Icon names identify owned artwork, never file paths, URLs or caller-supplied image data.
// The presenter maps these identifiers to its trusted resources.
type Icon string

const (
	NoIcon      Icon = ""
	InfoIcon    Icon = "info"
	WarningIcon Icon = "warning"
	DeleteIcon  Icon = "delete"
)

type Outcome uint8

const (
	Confirmed Outcome = iota + 1
	Cancelled
	Dismissed
	Discarded
)

var (
	ErrBusy        = errors.New("another confirmation is open")
	ErrUnavailable = errors.New("confirmation is not available")
	ErrStopped     = errors.New("confirmation service has stopped")
	ErrInvalid     = errors.New("confirmation request is invalid")
)

// Request contains plain text only. Source identifies the invoking owner instance, not just its subsystem.
// Owners must cancel the request context when that operation or screen is destroyed or replaced.
type Request struct {
	Kind          Kind
	Title         string
	Message       string
	ConfirmLabel  string
	DiscardLabel  string
	CancelLabel   string
	Icon          Icon
	Information   string
	Source        string
	InitialAction Action
}

type Presentation struct {
	ID uint64
	Request
}

// Ticket is returned only for an accepted request. Result delivers once, then closes.
// Discarded is available only for explicit three-way decisions. Revalidate intent before acting.
type Ticket struct {
	ID     uint64
	Result <-chan Outcome
}

type pending struct {
	presentation Presentation
	ctx          context.Context
	stop         func() bool
	result       chan Outcome
}

// Service admits one request without a queue. Its zero value is ready to attach a presenter.
type Service struct {
	mu        sync.Mutex
	nextID    uint64
	active    *pending
	presenter *Presenter
	closed    bool
}

func New() *Service { return &Service{} }

// Presenter is a single attachment lifetime. Old attachments cannot affect replacement presenters.
// It starts hidden; SetVisible(true) enables admission after the UI is ready and modal guards permit it.
type Presenter struct {
	service *Service
	changes chan struct{}
	visible bool
}

func (s *Service) Attach() (*Presenter, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrStopped
	}
	if s.presenter != nil {
		return nil, ErrBusy
	}
	p := &Presenter{service: s, changes: make(chan struct{}, 1)}
	s.presenter = p
	return p, nil
}

// Submit never waits for the presenter or result consumer. Admission failures have no result channel.
func (s *Service) Submit(ctx context.Context, request Request) (Ticket, error) {
	if ctx == nil || !valid(request) {
		return Ticket{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Ticket{}, ErrStopped
	}
	if err := ctx.Err(); err != nil {
		return Ticket{}, err
	}
	if s.presenter == nil || !s.presenter.visible {
		return Ticket{}, ErrUnavailable
	}
	if s.active != nil {
		return Ticket{}, ErrBusy
	}
	if request.Kind != Default {
		request.InitialAction = CancelAction
	}
	s.nextID++
	id := s.nextID
	result := make(chan Outcome, 1)
	s.active = &pending{
		presentation: Presentation{ID: id, Request: request},
		ctx:          ctx,
		result:       result,
	}
	s.active.stop = context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.active != nil && s.active.presentation.ID == id {
			s.finish(Dismissed)
		}
	})
	s.signal()
	return Ticket{ID: id, Result: result}, nil
}

func valid(r Request) bool {
	return r.Kind <= Destructive && r.InitialAction <= ConfirmAction &&
		(r.Icon == NoIcon || r.Icon == InfoIcon || r.Icon == WarningIcon || r.Icon == DeleteIcon) &&
		strings.TrimSpace(r.Title) != "" && strings.TrimSpace(r.Message) != "" &&
		strings.TrimSpace(r.ConfirmLabel) != "" && strings.TrimSpace(r.CancelLabel) != "" &&
		strings.TrimSpace(r.Source) != ""
}

// Changes is a coalesced wake-up, not an event queue. Read Current on each wake-up.
// It closes on presenter detach or service shutdown; no presenter callback runs under the service lock.
func (p *Presenter) Changes() <-chan struct{} { return p.changes }

func (p *Presenter) Current() (Presentation, bool) {
	s := p.service
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.presenter != p || s.active == nil {
		return Presentation{}, false
	}
	if s.active.ctx.Err() != nil {
		s.finish(Dismissed)
		return Presentation{}, false
	}
	return s.active.presentation, true
}

// Resolve consumes an ID before publishing a decision. Escape and explicit Cancel use Cancelled.
// The adapter must logically close its popup before calling Resolve to authorize an operation.
func (p *Presenter) Resolve(id uint64, outcome Outcome) bool {
	if outcome != Confirmed && outcome != Cancelled && outcome != Dismissed && outcome != Discarded {
		return false
	}
	s := p.service
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.presenter != p || s.active == nil || s.active.presentation.ID != id {
		return false
	}
	if outcome == Discarded && strings.TrimSpace(s.active.presentation.DiscardLabel) == "" {
		return false
	}
	// Cancellation must win even if its AfterFunc has not been scheduled yet.
	if s.active.ctx.Err() != nil {
		s.finish(Dismissed)
		return false
	}
	s.finish(outcome)
	return true
}

// SetVisible(false) dismisses the active request. Showing never restores a previous request.
// Ordinary loss of window focus must not call this method.
func (p *Presenter) SetVisible(visible bool) {
	s := p.service
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.presenter != p {
		return
	}
	p.visible = visible
	if !visible && s.active != nil {
		s.finish(Dismissed)
	}
}

func (p *Presenter) Close() {
	s := p.service
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.presenter != p {
		return
	}
	if s.active != nil {
		s.finish(Dismissed)
	}
	close(p.changes)
	s.presenter = nil
}

// CancelSource dismisses only the active request owned by this exact source instance.
func (s *Service) CancelSource(source string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil || s.active.presentation.Source != source {
		return false
	}
	s.finish(Dismissed)
	return true
}

// Close releases the pending caller without waiting for GUI work. It is safe to call repeatedly.
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.active != nil {
		s.finish(Dismissed)
	}
	if s.presenter != nil {
		close(s.presenter.changes)
		s.presenter = nil
	}
}

// finish requires mu. The result buffer has exactly one producer and one terminal value.
func (s *Service) finish(outcome Outcome) {
	r := s.active
	s.active = nil
	r.stop()
	r.result <- outcome
	close(r.result)
	s.signal()
}

func (s *Service) signal() {
	if s.presenter == nil {
		return
	}
	select {
	case s.presenter.changes <- struct{}{}:
	default:
	}
}
