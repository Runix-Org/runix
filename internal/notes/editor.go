package notes

import (
	"context"
	"errors"
	"sync"
	"time"
	"unicode/utf8"

	"runix/internal/markdown"
	"runix/internal/media"
)

// EditorState describes the latest local source, not merely the last completed save.
type EditorState string

const (
	Clean     EditorState = "clean"
	Dirty     EditorState = "dirty"
	Saving    EditorState = "saving"
	SaveError EditorState = "save_error"
)

var (
	ErrEditorClosed     = errors.New("note editor is closed")
	ErrEditorPaused     = errors.New("note editing is paused")
	ErrPreparationStale = errors.New("note changed during image preparation; insert the image again")
)

type editorTimer interface{ Stop() bool }

// Editors owns one editable controller per ID. Hosts transfer this controller, never
// construct a second writer. Constructed once per Notes Store through Editors().
type Editors struct {
	mu             sync.Mutex
	lifecycle      sync.Mutex
	store          *Store
	sessions       map[string]*Session
	paused, closed bool
	preparations   int
	after          func(time.Duration, func()) editorTimer
	save           func(context.Context, Note, []PendingAttachment) (Note, error)
}

// Session retains authoritative local Markdown. Native documents, cursor and Undo
// remain with the UI host. Every method is safe across timer/save/host goroutines.
type Session struct {
	owner             *Editors
	note              Note
	content           string
	sequence          uint64
	acknowledged      uint64
	state             EditorState
	err               error
	closed, exiting   bool
	running           chan struct{}
	saveDue           bool
	debounce, maximum editorTimer
	timerGeneration   uint64
	maximumGeneration uint64
	pending           map[string]PendingAttachment
	preparations      map[*Preparation]struct{}
	reads             map[*sessionRead]struct{}
	release           *media.NoteHold
	changes           chan struct{}
}

type sessionRead struct{ release func() }

// EditorSnapshot is immutable. Content always includes the latest accepted edit.
type EditorSnapshot struct {
	// Note is the last acknowledged save result. Revision zero is an unpersisted draft.
	Note     Note
	Content  string
	Sequence uint64
	State    EditorState
	Err      error
}

// Editors returns the Store's sole controller owner. Close it before closing DATA.
func (s *Store) Editors() *Editors {
	s.editorsMu.Lock()
	defer s.editorsMu.Unlock()
	if s.editors == nil {
		s.editors = &Editors{
			store: s, sessions: make(map[string]*Session),
			after: func(d time.Duration, f func()) editorTimer { return time.AfterFunc(d, f) },
			save:  s.SaveWithAttachments,
		}
	}
	return s.editors
}

// Open reuses an existing live session. An empty ID creates a stable unsaved draft.
func (e *Editors) Open(ctx context.Context, id string) (*Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrEditorClosed
	}
	if e.paused {
		return nil, ErrEditorPaused
	}
	if session := e.sessions[id]; session != nil {
		if session.exiting {
			return nil, ErrEditorPaused
		}
		return session, nil
	}
	var n Note
	var err error
	if id == "" {
		id, err = NewID()
		n.ID = id
	} else {
		n, err = e.store.Get(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	release, err := e.store.media.HoldNote(ctx, id)
	if err != nil {
		return nil, err
	}
	session := &Session{
		owner: e, note: n, content: n.Content, state: Clean, release: release,
		pending: make(map[string]PendingAttachment), preparations: make(map[*Preparation]struct{}),
		reads: make(map[*sessionRead]struct{}), changes: make(chan struct{}, 1),
	}
	e.sessions[id] = session
	return session, nil
}

func (s *Session) Snapshot() EditorSnapshot {
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	return EditorSnapshot{Note: s.note, Content: s.content, Sequence: s.sequence, State: s.state, Err: s.err}
}

// Changes coalesces invalidations without carrying source or running host callbacks.
// Read Snapshot after receiving; marshal any native updates to the GUI thread.
func (s *Session) Changes() <-chan struct{} { return s.changes }

func (s *Session) notifyLocked() {
	select {
	case s.changes <- struct{}{}:
	default:
	}
}

func (s *Session) admissionLocked() error {
	if s.closed || s.owner.closed {
		return ErrEditorClosed
	}
	if s.exiting || s.owner.paused {
		return ErrEditorPaused
	}
	return nil
}

func validateEditorContent(content string) error {
	if !utf8.ValidString(content) {
		return errors.New("note content is not valid UTF-8")
	}
	if len(content) > markdown.MaxInputBytes {
		return errors.New("note content is too large")
	}
	return nil
}

// Edit changes local source only. Save errors require explicit Flush/Retry; further
// keystrokes never replay an ambiguous commit automatically.
func (s *Session) Edit(content string) error {
	if err := validateEditorContent(content); err != nil {
		return err
	}
	s.owner.mu.Lock()
	defer s.owner.mu.Unlock()
	if err := s.admissionLocked(); err != nil {
		return err
	}
	s.editLocked(content)
	return nil
}

func (s *Session) editLocked(content string) {
	if content == s.content {
		return
	}
	s.content = content
	s.sequence++
	if s.err == nil {
		s.state = Dirty
		s.scheduleLocked()
	}
	s.notifyLocked()
}

func (s *Session) stopTimersLocked() {
	if s.debounce != nil {
		s.debounce.Stop()
		s.debounce = nil
	}
	if s.maximum != nil {
		s.maximum.Stop()
		s.maximum = nil
	}
	s.timerGeneration++
	s.maximumGeneration++
}

func (s *Session) scheduleLocked() {
	if s.closed || s.exiting || s.owner.paused || s.err != nil {
		return
	}
	if s.debounce != nil {
		s.debounce.Stop()
	}
	s.timerGeneration++
	generation := s.timerGeneration
	s.debounce = s.owner.after(500*time.Millisecond, func() {
		s.owner.mu.Lock()
		defer s.owner.mu.Unlock()
		if generation == s.timerGeneration {
			s.requestSaveLocked()
		}
	})
	if s.maximum == nil {
		maximumGeneration := s.maximumGeneration
		s.maximum = s.owner.after(5*time.Second, func() {
			s.owner.mu.Lock()
			defer s.owner.mu.Unlock()
			if maximumGeneration == s.maximumGeneration && !s.closed && !s.exiting && !s.owner.paused && s.err == nil {
				s.requestSaveLocked()
			}
		})
	}
}

func (s *Session) requestSaveLocked() {
	if s.running != nil {
		s.saveDue = true
		return
	}
	s.startLocked()
}

func (s *Session) pendingLocked() []PendingAttachment {
	if len(s.pending) == 0 {
		return nil
	}
	doc := markdown.Analyze(s.content)
	ids := imageAttachmentIDs(doc)
	var pending []PendingAttachment
	for _, id := range ids {
		if item, ok := s.pending[id]; ok {
			pending = append(pending, item)
		}
	}
	return pending
}

func (s *Session) startLocked() {
	if s.running != nil || s.closed || s.err != nil || s.sequence == s.acknowledged {
		return
	}
	s.saveDue = false
	s.stopTimersLocked()
	snapshot := s.note
	snapshot.Content = s.content
	sequence := s.sequence
	pending := s.pendingLocked()
	done := make(chan struct{})
	s.running = done
	s.state = Saving
	s.notifyLocked()
	go func() {
		// Host cancellation stops waiting, not a commit that may already have won.
		saved, err := s.owner.save(context.Background(), snapshot, pending)
		s.owner.mu.Lock()
		defer s.owner.mu.Unlock()
		s.running = nil
		if err != nil {
			s.err = err
			s.state = SaveError
			s.stopTimersLocked()
		} else {
			s.note = saved
			s.acknowledged = sequence
			for _, item := range pending {
				item.Staged.Release()
				delete(s.pending, item.ID)
			}
			if sequence == s.sequence {
				s.state = Clean
			} else {
				s.state = Dirty
				if s.saveDue && !s.exiting && !s.owner.paused {
					s.startLocked()
				} else {
					s.scheduleLocked()
				}
			}
		}
		close(done)
		s.notifyLocked()
	}()
}

// Flush is the common Ctrl+S/Retry/Back/switch/hide/mutation contract. It waits
// for the latest accepted source; cancellation retains all live input/resources.
// A failed autosave is retried once explicitly, never in an automatic loop.
func (s *Session) Flush(ctx context.Context) error {
	return s.flush(ctx, false)
}

func (s *Session) flush(ctx context.Context, allowPaused bool) error {
	e := s.owner
	e.mu.Lock()
	if s.closed {
		e.mu.Unlock()
		return ErrEditorClosed
	}
	if (e.paused || s.exiting) && !allowPaused {
		e.mu.Unlock()
		return ErrEditorPaused
	}
	s.err = nil
	for {
		if s.closed {
			e.mu.Unlock()
			return ErrEditorClosed
		}
		if (e.paused || s.exiting) && !allowPaused {
			e.mu.Unlock()
			return ErrEditorPaused
		}
		if err := ctx.Err(); err != nil {
			e.mu.Unlock()
			return err
		}
		if s.err != nil {
			err := s.err
			e.mu.Unlock()
			return err
		}
		if s.running == nil && s.sequence == s.acknowledged {
			s.state = Clean
			e.mu.Unlock()
			return nil
		}
		s.startLocked()
		done := s.running
		e.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
		e.mu.Lock()
	}
}

// Hide attempts a flush but never closes a session or requests focus on failure.
func (s *Session) Hide(ctx context.Context) error { return s.Flush(ctx) }

// ReadMedia binds an original-byte read hold to this session or explicit release.
func (s *Session) ReadMedia(ctx context.Context, id string) ([]byte, func(), error) {
	e := s.owner
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := s.admissionLocked(); err != nil {
		return nil, nil, err
	}
	if pending, ok := s.pending[id]; ok {
		payload, err := pending.Staged.Bytes()
		if err != nil {
			return nil, nil, err
		}
		return payload, func() {}, nil
	}
	payload, release, err := e.store.media.Read(ctx, s.note.ID, id)
	if err != nil {
		return nil, nil, err
	}
	read := &sessionRead{release: release}
	s.reads[read] = struct{}{}
	return payload, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if _, ok := s.reads[read]; ok {
			read.release()
			delete(s.reads, read)
		}
	}, nil
}

// Preparation owns an asynchronous insertion admission. The worker must always
// call Complete or Finish, including after Context is cancelled.
type Preparation struct {
	session  *Session
	Context  context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	sequence uint64
}

func (s *Session) BeginPreparation(ctx context.Context) (*Preparation, error) {
	e := s.owner
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := s.admissionLocked(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e.preparations >= media.MaxDecodeConcurrency {
		return nil, media.ErrStagingFull
	}
	work, cancel := context.WithCancel(ctx)
	p := &Preparation{session: s, Context: work, cancel: cancel, done: make(chan struct{}), sequence: s.sequence}
	s.preparations[p] = struct{}{}
	e.preparations++
	return p, nil
}

func (p *Preparation) finishLocked() {
	if _, ok := p.session.preparations[p]; !ok {
		return
	}
	p.cancel()
	delete(p.session.preparations, p)
	p.session.owner.preparations--
	close(p.done)
}

func (p *Preparation) Finish() {
	p.session.owner.mu.Lock()
	defer p.session.owner.mu.Unlock()
	p.finishLocked()
}

// Complete atomically inserts prepared source/resources only into the captured
// unchanged session. On success staging ownership transfers to the session;
// on rejection the worker still owns staging and must release it.
func (p *Preparation) Complete(content string, pending []PendingAttachment) error {
	s := p.session
	e := s.owner
	e.mu.Lock()
	defer e.mu.Unlock()
	defer p.finishLocked()
	if err := p.Context.Err(); err != nil {
		return err
	}
	if err := s.admissionLocked(); err != nil {
		return err
	}
	if p.sequence != s.sequence {
		return ErrPreparationStale
	}
	if err := validateEditorContent(content); err != nil {
		return err
	}
	if err := validatePendingAttachments(imageAttachmentIDs(markdown.Analyze(content)), pending); err != nil {
		return err
	}
	if len(s.pending)+len(pending) > media.MaxStagedItems {
		return media.ErrStagingFull
	}
	for index, item := range pending {
		if _, exists := s.pending[item.ID]; exists {
			return errors.New("image is already pending")
		}
		for _, existing := range s.pending {
			if existing.Staged == item.Staged {
				return errors.New("image staging is already pending")
			}
		}
		for _, other := range pending[:index] {
			if other.Staged == item.Staged {
				return errors.New("image staging is already pending")
			}
		}
	}
	for _, item := range pending {
		s.pending[item.ID] = item
	}
	if content == s.content && len(pending) != 0 {
		s.sequence++
		if s.err == nil {
			s.state = Dirty
			s.scheduleLocked()
		}
		s.notifyLocked()
	}
	s.editLocked(content)
	return nil
}
