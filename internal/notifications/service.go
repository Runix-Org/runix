package notifications

import (
	"sync"
	"sync/atomic"
	"time"
)

type Severity string

const (
	Info     Severity = "info"
	Success  Severity = "success"
	Warning  Severity = "warning"
	Error    Severity = "error"
	Progress Severity = "progress"
)

type Persistence uint8

const (
	Persistent Persistence = iota
	Session
	Ephemeral
)

type Message struct {
	Source         string
	Severity       Severity
	Title          string
	Message        string
	Details        string
	Code           string
	Group          string
	Persistence    Persistence
	Scope          string
	Progress       *float64
	Duration       time.Duration
	Manual         bool
	Background     bool
	SessionDetails string
	Actions        []Action
}

type Publisher interface{ Create(Message) (uint64, bool) }

type Action struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Kind        string `json:"kind"`
	Section     string `json:"section,omitempty"`
	Enabled     bool   `json:"enabled"`
	Busy        bool   `json:"busy"`
	Destructive bool   `json:"destructive"`
}

type ActionRequest struct {
	ID       uint64 `json:"id"`
	Revision uint64 `json:"revision"`
	ActionID string `json:"action_id"`
}

type actionOwner struct {
	dispatch func(string) bool
}

type Entry struct {
	ID                uint64        `json:"id"`
	Source            string        `json:"source"`
	Severity          Severity      `json:"severity"`
	Title             string        `json:"title"`
	Message           string        `json:"message"`
	Details           string        `json:"details"`
	SessionDetails    string        `json:"session_details,omitempty"`
	Code              string        `json:"code"`
	Group             string        `json:"group"`
	Persistence       Persistence   `json:"persistence"`
	Scope             string        `json:"scope,omitempty"`
	Progress          *float64      `json:"progress,omitempty"`
	Duration          time.Duration `json:"duration"`
	Manual            bool          `json:"manual"`
	Count             uint64        `json:"count"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
	CompletedAt       time.Time     `json:"completed_at,omitempty"`
	Read              bool          `json:"read"`
	ActionRevision    uint64        `json:"action_revision"`
	Actions           []Action      `json:"actions,omitempty"`
	ActionUnavailable string        `json:"action_unavailable,omitempty"`
}

var settingsSections = map[string]struct{}{
	"general": {}, "appearance": {}, "shortcut": {}, "browser": {}, "calculator": {},
}

func validAction(a Action) bool {
	if a.ID == "" || a.Label == "" {
		return false
	}
	switch a.Kind {
	case "settings":
		_, ok := settingsSections[a.Section]
		return ok
	case "retry", "cancel":
		return a.Section == ""
	default:
		return false
	}
}

func cloneActions(actions []Action) []Action { return append([]Action(nil), actions...) }

func bumpRevision(e *Entry) { e.ActionRevision++ }

func cloneEntry(e Entry) Entry {
	e.Progress = cloneProgress(e.Progress)
	e.Actions = cloneActions(e.Actions)
	return e
}

type PersistentEntry struct {
	ID                uint64        `json:"id"`
	Source            string        `json:"source"`
	Severity          Severity      `json:"severity"`
	Title             string        `json:"title"`
	Message           string        `json:"message"`
	Details           string        `json:"details"`
	Code              string        `json:"code"`
	Group             string        `json:"group"`
	Persistence       Persistence   `json:"persistence"`
	Scope             string        `json:"scope,omitempty"`
	Progress          *float64      `json:"progress,omitempty"`
	Duration          time.Duration `json:"duration"`
	Manual            bool          `json:"manual"`
	Count             uint64        `json:"count"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
	CompletedAt       time.Time     `json:"completed_at,omitempty"`
	Read              bool          `json:"read"`
	ActionUnavailable string        `json:"action_unavailable,omitempty"`
	Actions           []Action      `json:"actions,omitempty"`
}

func (e Entry) PersistentProjection() (PersistentEntry, bool) {
	if e.Persistence != Persistent {
		return PersistentEntry{}, false
	}
	actions := make([]Action, 0, len(e.Actions))
	for _, action := range e.Actions {
		if action.Kind == "settings" && validAction(action) {
			actions = append(actions, action)
		}
	}
	return PersistentEntry{
		ID: e.ID, Source: e.Source, Severity: e.Severity, Title: e.Title, Message: e.Message,
		Details: e.Details, Code: e.Code, Group: e.Group, Persistence: e.Persistence, Scope: e.Scope,
		Progress: cloneProgress(e.Progress), Duration: e.Duration, Manual: e.Manual, Count: e.Count,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, CompletedAt: e.CompletedAt, Read: e.Read,
		Actions: actions, ActionUnavailable: unavailableActionText(e),
	}, true
}

func unavailableActionText(e Entry) string {
	if e.ActionUnavailable != "" {
		return e.ActionUnavailable
	}
	for _, action := range e.Actions {
		if action.Kind != "settings" {
			return "This action cannot be resumed after restart."
		}
	}
	if e.Severity == Progress {
		return "This operation cannot be resumed after restart."
	}
	return ""
}

func (s *Service) queueRecord(r *record) bool {
	if r.queued || s.active == r.entry.ID {
		return true
	}
	if len(s.queue) >= s.options.QueueLimit {
		oldestLow := -1
		for i, id := range s.queue {
			queued := s.records[id]
			if priority(queued.entry.Severity) <= 2 &&
				(oldestLow < 0 || queued.sequence < s.records[s.queue[oldestLow]].sequence) {
				oldestLow = i
			}
		}
		if oldestLow < 0 {
			s.suppress()
			return false
		}
		id := s.queue[oldestLow]
		s.queue = append(s.queue[:oldestLow], s.queue[oldestLow+1:]...)
		if queued := s.records[id]; queued != nil {
			queued.queued = false
			s.collect(queued)
		}
		s.suppress()
	}
	s.sequence++
	r.sequence = s.sequence
	r.queued = true
	r.remaining = s.duration(r.entry)
	s.queue = append(s.queue, r.entry.ID)
	return true
}

func (s *Service) suppress() {
	if s.suppressed < ^uint64(0) {
		s.suppressed++
	}
}

type Options struct {
	Now                                                           func() time.Time
	ErrorDuration, WarningDuration, InfoDuration, SuccessDuration time.Duration
	QueueLimit                                                    int
	QueueAge                                                      time.Duration
	HistoryLimit                                                  int
	HistoryAge                                                    time.Duration
	PresentInfo, PresentSuccess, Desktop, ReducedMotion           bool
}

func DefaultOptions() Options {
	return Options{
		Now: time.Now, ErrorDuration: 10 * time.Second, WarningDuration: 7 * time.Second,
		InfoDuration: 4 * time.Second, SuccessDuration: 3 * time.Second, QueueLimit: 32,
		QueueAge: 30 * time.Second, HistoryLimit: 500, HistoryAge: 30 * 24 * time.Hour,
		PresentInfo: true, PresentSuccess: true, Desktop: true, ReducedMotion: false,
	}
}

type record struct {
	entry             Entry
	operation, queued bool
	retained          bool
	remaining         time.Duration
	reading           bool
	sequence          uint64
	restored          bool
	busyActions       map[string]bool
	desktopRevision   uint64
	desktopEligible   bool
}

type Service struct {
	mu              sync.Mutex
	mutationMu      sync.Mutex
	options         Options
	records         map[uint64]*record
	history         []uint64
	queue           []uint64
	active          uint64
	nextID          uint64
	sequence        uint64
	presented       uint64
	visible, closed bool
	suppressed      uint64
	changes         chan struct{}
	persistence     *persistenceState
	unsaved         atomic.Bool
	owners          map[uint64]actionOwner
	desktopEvents   chan DesktopEvent
}

func New() *Service { return NewWithOptions(DefaultOptions()) }
func NewWithOptions(o Options) *Service {
	d := DefaultOptions()
	if o.Now == nil {
		o.Now = d.Now
	}
	if o.ErrorDuration <= 0 {
		o.ErrorDuration = d.ErrorDuration
	}
	if o.WarningDuration <= 0 {
		o.WarningDuration = d.WarningDuration
	}
	if o.InfoDuration <= 0 {
		o.InfoDuration = d.InfoDuration
	}
	if o.SuccessDuration <= 0 {
		o.SuccessDuration = d.SuccessDuration
	}
	if o.QueueLimit <= 0 {
		o.QueueLimit = d.QueueLimit
	}
	if o.QueueAge <= 0 {
		o.QueueAge = d.QueueAge
	}
	if o.HistoryLimit <= 0 {
		o.HistoryLimit = d.HistoryLimit
	}
	if o.HistoryAge <= 0 {
		o.HistoryAge = d.HistoryAge
	}
	return &Service{
		options: o, records: make(map[uint64]*record),
		changes: make(chan struct{}, 1), owners: make(map[uint64]actionOwner),
		desktopEvents: make(chan DesktopEvent, desktopQueueLimit),
	}
}
func (s *Service) Changes() <-chan struct{} { return s.changes }
func (s *Service) signal() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

func validSeverity(v Severity) bool {
	return v == Info || v == Success || v == Warning || v == Error || v == Progress
}

func validProgress(value *float64) bool {
	return value == nil || (*value >= 0 && *value <= 1)
}
func terminal(v Severity) bool { return v == Info || v == Success || v == Warning || v == Error }
func (s *Service) Create(m Message) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !validSeverity(m.Severity) || !validProgress(m.Progress) ||
		m.Persistence > Ephemeral || m.Duration < 0 {
		return 0, false
	}
	now := s.options.Now()
	if m.Group != "" && m.Severity != Progress {
		for _, r := range s.records {
			if !r.operation && r.retained && (r.queued || s.active == r.entry.ID) &&
				r.entry.Source == m.Source && r.entry.Group == m.Group &&
				r.entry.Persistence == m.Persistence && r.entry.Scope == m.Scope {
				r.entry.Count++
				bumpRevision(&r.entry)
				applyOperation(&r.entry, m, now)
				r.entry.CompletedAt = now
				if m.Severity == Warning || m.Severity == Error {
					r.entry.Read = false
				}
				r.remaining = s.duration(r.entry)
				s.schedule()
				s.prune(now)
				s.signal()
				s.persistEntry(r)
				s.publishDesktop(r, m.Background)
				return r.entry.ID, true
			}
		}
	}
	id, ok := s.allocateID()
	if !ok {
		return 0, false
	}
	e := Entry{ID: id, Count: 1, CreatedAt: now, Read: m.Severity != Warning && m.Severity != Error, ActionRevision: 1}
	applyMutable(&e, m, now)
	filterActions(&e)
	r := &record{entry: e, operation: m.Severity == Progress, retained: m.Persistence != Ephemeral}
	s.records[e.ID] = r
	if m.Persistence != Ephemeral {
		s.history = append(s.history, e.ID)
	}
	if !r.operation {
		r.entry.CompletedAt = now
	}
	if s.eligible(r) {
		s.queueRecord(r)
		if m.Persistence == Ephemeral && !r.operation && !r.queued && s.active != e.ID {
			delete(s.records, e.ID)
		}
	} else if m.Persistence == Ephemeral && !r.operation {
		delete(s.records, e.ID)
	}
	s.schedule()
	s.prune(now)
	s.signal()
	s.persistEntry(r)
	s.publishDesktop(r, m.Background)
	return e.ID, true
}

func filterActions(e *Entry) {
	valid := e.Actions[:0]
	for _, action := range e.Actions {
		duplicate := false
		for _, existing := range valid {
			if existing.ID == action.ID {
				duplicate = true
				break
			}
		}
		if action.Kind == "settings" && validAction(action) && !duplicate {
			valid = append(valid, action)
		} else {
			e.ActionUnavailable = "This action is no longer available."
		}
	}
	e.Actions = valid
}

func (s *Service) RegisterActionOwner(id uint64, actions []Action, dispatch func(string) bool) bool {
	if dispatch == nil {
		s.UnregisterActionOwner(id)
		return true
	}
	if len(actions) == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if s.closed || r == nil || r.restored {
		return false
	}
	ids := make(map[string]struct{}, len(actions))
	for _, action := range actions {
		if !validAction(action) || action.Kind == "settings" {
			return false
		}
		if _, duplicate := ids[action.ID]; duplicate {
			return false
		}
		ids[action.ID] = struct{}{}
		for _, existing := range r.entry.Actions {
			if existing.Kind == "settings" && existing.ID == action.ID {
				return false
			}
		}
	}
	kept := r.entry.Actions[:0]
	for _, existing := range r.entry.Actions {
		if existing.Kind == "settings" {
			kept = append(kept, existing)
		}
	}
	r.entry.Actions = kept
	r.entry.Actions = append(r.entry.Actions, actions...)
	s.owners[id] = actionOwner{dispatch: dispatch}
	r.busyActions = nil
	r.entry.ActionUnavailable = ""
	s.persistEntry(r)
	bumpRevision(&r.entry)
	s.signal()
	return true
}

func (s *Service) UnregisterActionOwner(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.owners[id]; ok {
		delete(s.owners, id)
		if r := s.records[id]; r != nil {
			kept := r.entry.Actions[:0]
			for _, action := range r.entry.Actions {
				if action.Kind == "settings" {
					kept = append(kept, action)
				}
			}
			r.entry.Actions = kept
			r.entry.ActionUnavailable = "This action is no longer available."
			s.persistEntry(r)
			bumpRevision(&r.entry)
			s.signal()
		}
	}
}

func (s *Service) ValidateAction(id, revision uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	return !s.closed && r != nil && r.entry.ActionRevision == revision
}

func (s *Service) DispatchAction(request ActionRequest) (Action, bool) {
	s.mu.Lock()
	r := s.records[request.ID]
	if s.closed || r == nil || r.entry.ActionRevision != request.Revision {
		s.mu.Unlock()
		return Action{}, false
	}
	var action Action
	for _, candidate := range r.entry.Actions {
		if candidate.ID == request.ActionID {
			action = candidate
			break
		}
	}
	owner, hasOwner := s.owners[request.ID]
	if action.ID == "" || !action.Enabled || action.Busy || r.busyActions[request.ActionID] {
		s.mu.Unlock()
		return Action{}, false
	}
	if action.Kind == "settings" {
		bumpRevision(&r.entry)
		s.signal()
		s.mu.Unlock()
		return action, true
	}
	if !hasOwner || owner.dispatch == nil || (action.Kind != "retry" && action.Kind != "cancel") {
		s.mu.Unlock()
		return Action{}, false
	}
	if r.busyActions == nil {
		r.busyActions = make(map[string]bool)
	}
	r.busyActions[action.ID] = true
	setActionBusy(&r.entry, action.ID, true)
	action.Busy = true
	bumpRevision(&r.entry)
	dispatch := owner.dispatch
	s.signal()
	s.mu.Unlock()
	accepted := dispatch(action.ID)
	if !accepted {
		s.mu.Lock()
		if current := s.records[request.ID]; current != nil {
			delete(current.busyActions, action.ID)
			setActionBusy(&current.entry, action.ID, false)
			bumpRevision(&current.entry)
			s.signal()
		}
		s.mu.Unlock()
		return Action{}, false
	}
	return action, true
}

func setActionBusy(entry *Entry, id string, busy bool) {
	for i := range entry.Actions {
		if entry.Actions[i].ID == id {
			entry.Actions[i].Busy = busy
			return
		}
	}
}

func applyMutable(e *Entry, m Message, now time.Time) {
	e.Source = m.Source
	e.Severity = m.Severity
	e.Title = m.Title
	e.Message = m.Message
	e.Details = m.Details
	e.Code = m.Code
	e.Group = m.Group
	e.Persistence = m.Persistence
	e.Scope = m.Scope
	e.Progress = cloneProgress(m.Progress)
	e.Duration = m.Duration
	e.Manual = m.Manual
	e.SessionDetails = m.SessionDetails
	e.Actions = cloneActions(m.Actions)
	e.UpdatedAt = now
}

func applyOperation(e *Entry, m Message, now time.Time) {
	e.Severity = m.Severity
	e.Title = m.Title
	e.Message = m.Message
	e.Details = m.Details
	e.Code = m.Code
	e.Progress = cloneProgress(m.Progress)
	e.Duration = m.Duration
	e.Manual = m.Manual
	e.SessionDetails = m.SessionDetails
	if m.Actions != nil {
		e.Actions = cloneActions(m.Actions)
		filterActions(e)
	}
	e.UpdatedAt = now
}

func sameActions(a, b []Action) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cloneProgress(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func (s *Service) duration(e Entry) time.Duration {
	if e.Manual || e.Severity == Progress {
		return 0
	}
	if e.Duration > 0 {
		return e.Duration
	}
	switch e.Severity {
	case Error:
		return s.options.ErrorDuration
	case Warning:
		return s.options.WarningDuration
	case Success:
		return s.options.SuccessDuration
	case Info:
		return s.options.InfoDuration
	}
	return 0
}

func (s *Service) eligible(r *record) bool {
	return (r.entry.Severity != Info || s.options.PresentInfo) &&
		(r.entry.Severity != Success || s.options.PresentSuccess)
}

func priority(v Severity) int {
	switch v {
	case Error:
		return 5
	case Warning:
		return 4
	case Progress:
		return 3
	case Success, Info:
		return 2
	}
	return 0
}

func (s *Service) choose() int {
	best := -1
	for i, id := range s.queue {
		r := s.records[id]
		if r == nil {
			continue
		}
		if best < 0 || priority(r.entry.Severity) > priority(s.records[s.queue[best]].entry.Severity) ||
			(priority(r.entry.Severity) == priority(s.records[s.queue[best]].entry.Severity) &&
				r.sequence < s.records[s.queue[best]].sequence) {
			best = i
		}
	}
	return best
}

func (s *Service) schedule() {
	if !s.visible {
		return
	}
	i := s.choose()
	if i < 0 {
		return
	}
	next := s.records[s.queue[i]]
	if current := s.records[s.active]; current != nil {
		if priority(next.entry.Severity) <= priority(current.entry.Severity) {
			return
		}
		// Swap the selected queued entry with the interrupted one; queue size stays bounded.
		s.queue[i] = current.entry.ID
		current.queued = true
	} else {
		s.queue = append(s.queue[:i], s.queue[i+1:]...)
	}
	next.queued = false
	s.active = next.entry.ID
}
func validUpdate(m Message) bool { return m.Severity == Progress }
func (s *Service) Update(id uint64, m Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if s.closed || r == nil || r.restored || !r.operation || !validUpdate(m) || !validProgress(m.Progress) {
		return false
	}
	if r.entry.Title != m.Title || r.entry.Message != m.Message || r.entry.Details != m.Details ||
		r.entry.Code != m.Code || r.entry.SessionDetails != m.SessionDetails ||
		(m.Actions != nil && !sameActions(r.entry.Actions, m.Actions)) {
		bumpRevision(&r.entry)
	}
	applyOperation(&r.entry, m, s.options.Now())
	s.signal()
	s.persistEntry(r)
	return true
}

func (s *Service) Complete(id uint64, m Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if s.closed || r == nil || r.restored || !r.operation || !terminal(m.Severity) || !validProgress(m.Progress) {
		return false
	}
	wasPending := r.queued
	wasActive := s.active == id
	applyOperation(&r.entry, m, s.options.Now())
	bumpRevision(&r.entry)
	r.entry.CompletedAt = r.entry.UpdatedAt
	r.entry.Read = m.Severity != Warning && m.Severity != Error
	r.operation = false
	if _, exists := s.owners[id]; exists {
		delete(s.owners, id)
		clear(r.busyActions)
		kept := r.entry.Actions[:0]
		for _, action := range r.entry.Actions {
			if action.Kind == "settings" {
				kept = append(kept, action)
			}
		}
		r.entry.Actions = kept
	}
	if wasPending || wasActive {
		r.remaining = s.duration(r.entry)
	}
	s.collect(r)
	if !wasActive {
		s.schedule()
	}
	s.prune(r.entry.UpdatedAt)
	s.persistEntry(r)
	s.publishDesktop(r, m.Background)
	s.signal()
	return true
}

func (s *Service) Get(id uint64) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if r == nil {
		return Entry{}, false
	}
	return cloneEntry(r.entry), true
}

// Detail returns a live entry and whether it still belongs to retained history.
func (s *Service) Detail(id uint64) (entry Entry, available, retained bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if r == nil {
		return Entry{}, false, false
	}
	entry = cloneEntry(r.entry)
	return entry, true, r.retained
}

func (s *Service) Snapshot() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(s.history))
	for _, id := range s.history {
		if r := s.records[id]; r != nil {
			out = append(out, cloneEntry(r.entry))
		}
	}
	return out
}

func (s *Service) Presentation() ([]Entry, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Entry{}
	if r := s.records[s.active]; r != nil {
		out = append(out, cloneEntry(r.entry))
	}
	return out, len(s.queue)
}

func (s *Service) removeQueue(id uint64) bool {
	for i, v := range s.queue {
		if v == id {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			return true
		}
	}
	return false
}

func (s *Service) collect(r *record) {
	if !r.retained && !r.operation && s.active != r.entry.ID && !r.queued && s.presented != r.entry.ID {
		delete(s.records, r.entry.ID)
		delete(s.owners, r.entry.ID)
	}
}

func (s *Service) Dismiss(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if r == nil {
		return
	}
	changed := s.removeQueue(id)
	if s.active == id {
		s.active = 0
		s.presented = 0
		changed = true
	}
	if !changed {
		return
	}
	bumpRevision(&r.entry)
	r.queued = false
	s.collect(r)
	s.schedule()
	s.signal()
}

func (s *Service) DismissAction(id, revision uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if s.closed || r == nil || r.entry.ActionRevision != revision {
		return false
	}
	changed := s.removeQueue(id)
	if s.active == id {
		s.active = 0
		s.presented = 0
		changed = true
	}
	if !changed {
		return false
	}
	bumpRevision(&r.entry)
	r.queued = false
	s.collect(r)
	s.schedule()
	s.signal()
	return true
}

func (s *Service) MarkReadAction(id, revision uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if s.closed || r == nil || r.entry.ActionRevision != revision || r.entry.Read {
		return false
	}
	r.entry.Read = true
	bumpRevision(&r.entry)
	s.signal()
	s.persistEntry(r)
	return true
}

func (s *Service) SetPresented(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.records[s.presented]
	if id == 0 || s.active == id {
		s.presented = id
	}
	if previous != nil {
		s.collect(previous)
	}
}

func (s *Service) SetVisible(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.visible == v {
		return
	}
	s.visible = v
	if !v {
		s.presented = 0
	} else {
		s.schedule()
	}
	s.signal()
}

func (s *Service) SetReading(id uint64, v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.records[id]; r != nil && r.reading != v {
		r.reading = v
		s.signal()
	}
}

func (s *Service) MarkRead(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.records[id]; r != nil && !r.entry.Read {
		r.entry.Read = true
		bumpRevision(&r.entry)
		s.signal()
		s.persistEntry(r)
	}
}

func (s *Service) EndScope(scope string) {
	if scope == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, r := range s.records {
		if r.entry.Scope != scope {
			continue
		}
		if s.removeQueue(id) {
			r.queued = false
			changed = true
		}
		if s.active == id {
			s.active = 0
			s.presented = 0
			changed = true
		}
		s.collect(r)
	}
	if changed {
		s.schedule()
		s.signal()
	}
}

func (s *Service) Advance(elapsed time.Duration) {
	if elapsed <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.options.Now()
	changed := false
	for i := 0; i < len(s.queue); {
		id := s.queue[i]
		r := s.records[id]
		if (r.entry.Severity == Info || r.entry.Severity == Success) &&
			now.Sub(r.entry.UpdatedAt) >= s.options.QueueAge {
			s.queue = append(s.queue[:i], s.queue[i+1:]...)
			r.queued = false
			s.collect(r)
			changed = true
			continue
		}
		i++
	}
	if s.visible && s.presented != 0 {
		r := s.records[s.presented]
		if r != nil && !r.reading && r.remaining > 0 {
			r.remaining -= elapsed
			if r.remaining <= 0 {
				id := s.presented
				s.presented = 0
				if s.active == id {
					s.active = 0
				}
				r.queued = false
				s.removeQueue(id)
				s.collect(r)
				changed = true
			}
		}
	}
	before := s.active
	s.schedule()
	changed = changed || before != s.active
	if s.prune(now) {
		changed = true
	}
	if changed {
		s.signal()
	}
}

// prune removes completed history without ending active presentations or operations.
func (s *Service) prune(now time.Time) bool {
	changed := false
	completed := 0
	for i := 0; i < len(s.history); {
		r := s.records[s.history[i]]
		if !r.operation && now.Sub(r.entry.CompletedAt) >= s.options.HistoryAge {
			s.dropHistory(i)
			changed = true
			continue
		}
		if !r.operation {
			completed++
		}
		i++
	}
	for completed > s.options.HistoryLimit {
		oldest := -1
		for i, id := range s.history {
			r := s.records[id]
			if r.operation {
				continue
			}
			if oldest < 0 || r.entry.CompletedAt.Before(s.records[s.history[oldest]].entry.CompletedAt) {
				oldest = i
			}
		}
		s.dropHistory(oldest)
		completed--
		changed = true
	}
	return changed
}

func (s *Service) dropHistory(index int) {
	r := s.records[s.history[index]]
	s.history = append(s.history[:index], s.history[index+1:]...)
	r.retained = false
	s.persistDelete(r.entry.ID)
	s.collect(r)
}

// ReducedMotion reports the immutable motion policy selected at service creation.
func (s *Service) ReducedMotion() bool { return s.options.ReducedMotion }
func (s *Service) Suppressed() uint64  { s.mu.Lock(); defer s.mu.Unlock(); return s.suppressed }
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		clear(s.owners)
		s.signal()
	}
}
func (s *Service) Unsaved() bool { return s.unsaved.Load() }
