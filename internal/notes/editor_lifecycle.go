package notes

import (
	"context"
	"errors"
	"sync"

	"runix/internal/media"
)

func waitEditorWork(ctx context.Context, pending []<-chan struct{}) error {
	for _, done := range pending {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
		}
	}
	return nil
}

func (s *Session) cancelPreparationsLocked() []<-chan struct{} {
	pending := make([]<-chan struct{}, 0, len(s.preparations))
	for p := range s.preparations {
		p.cancel()
		pending = append(pending, p.done)
	}
	return pending
}

func (s *Session) resumeLocked() {
	s.exiting = false
	if s.sequence != s.acknowledged && s.err == nil {
		s.scheduleLocked()
	}
	s.notifyLocked()
}

// Close flushes before releasing the session. confirmedDiscard must come from an
// explicit user decision; false retains all input on failure. In-flight commits
// always finish before discard, which cannot undo committed data.
func (s *Session) Close(ctx context.Context, confirmedDiscard bool) error {
	e := s.owner
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	e.mu.Lock()
	if s.closed {
		e.mu.Unlock()
		return nil
	}
	if e.paused {
		e.mu.Unlock()
		return ErrEditorPaused
	}
	s.exiting = true
	s.stopTimersLocked()
	pending := s.cancelPreparationsLocked()
	if s.running != nil {
		pending = append(pending, s.running)
	}
	e.mu.Unlock()
	err := waitEditorWork(ctx, pending)
	if err == nil && !confirmedDiscard {
		err = s.flush(ctx, true)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err == nil {
		err = s.release.Release()
	}
	if err != nil {
		s.resumeLocked()
		return err
	}
	s.closeLocked()
	return nil
}

func (s *Session) closeLocked() {
	s.stopTimersLocked()
	for _, item := range s.pending {
		item.Staged.Release()
	}
	clear(s.pending)
	for read := range s.reads {
		read.release()
	}
	clear(s.reads)
	s.closed = true
	delete(s.owner.sessions, s.note.ID)
	s.notifyLocked()
}

// Quiesce stops edit/open/preparation admission, cancels and joins preparation,
// then flushes every session BEFORE any DATA maintenance gate is taken. Release
// the DATA gate before calling resume. Failed flush automatically restores editing.
func (e *Editors) Quiesce(ctx context.Context) (resume func(), err error) {
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	return e.quiesce(ctx)
}

func (e *Editors) quiesce(ctx context.Context) (func(), error) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil, ErrEditorClosed
	}
	if e.paused {
		e.mu.Unlock()
		return nil, ErrEditorPaused
	}
	e.paused = true
	sessions := make([]*Session, 0, len(e.sessions))
	var pending []<-chan struct{}
	for _, s := range e.sessions {
		s.stopTimersLocked()
		pending = append(pending, s.cancelPreparationsLocked()...)
		sessions = append(sessions, s)
	}
	e.mu.Unlock()
	var resumed sync.Once
	resume := func() {
		resumed.Do(func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			if !e.paused || e.closed {
				return
			}
			e.paused = false
			for _, s := range sessions {
				s.resumeLocked()
			}
		})
	}
	if err := waitEditorWork(ctx, pending); err != nil {
		resume()
		return nil, err
	}
	for _, s := range sessions {
		if err := s.flush(ctx, true); err != nil {
			resume()
			return nil, err
		}
	}
	return resume, nil
}

// Shutdown decides failed saves while models are still live. On failure it retains
// the controllers and reopens admission; the caller must not tear down Qt/DATA.
// On success all saves/preparations are joined and new admission stays closed.
func (e *Editors) Shutdown(ctx context.Context) error {
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return nil
	}
	resume, err := e.quiesce(ctx)
	if err != nil {
		return err
	}
	e.mu.Lock()
	holds := make([]*media.NoteHold, 0, len(e.sessions))
	for _, s := range e.sessions {
		holds = append(holds, s.release)
	}
	err = e.store.media.ReleaseNoteHolds(ctx, holds...)
	if err == nil {
		for _, s := range e.sessions {
			s.closeLocked()
		}
		e.closed = true
	}
	e.mu.Unlock()
	if err != nil {
		resume()
	}
	return err
}

// RecoverDuplicate saves current LOCAL text/resources under a new ID, without
// replacing a conflicting committed record or abandoning the original session.
// The result is a committed note; opening it is a separate host operation.
func (s *Session) RecoverDuplicate(ctx context.Context) (Note, error) {
	e := s.owner
	e.lifecycle.Lock()
	defer e.lifecycle.Unlock()
	e.mu.Lock()
	if err := s.admissionLocked(); err != nil {
		e.mu.Unlock()
		return Note{}, err
	}
	s.exiting = true
	s.stopTimersLocked()
	pendingWork := s.cancelPreparationsLocked()
	if s.running != nil {
		pendingWork = append(pendingWork, s.running)
	}
	e.mu.Unlock()
	if err := waitEditorWork(ctx, pendingWork); err != nil {
		e.mu.Lock()
		s.resumeLocked()
		e.mu.Unlock()
		return Note{}, err
	}
	e.mu.Lock()
	local := s.note
	local.Content = s.content
	pending := s.pendingLocked()
	e.mu.Unlock()
	saved, err := e.store.recoverDraft(ctx, local, pending)
	e.mu.Lock()
	s.resumeLocked()
	e.mu.Unlock()
	return saved, err
}

// SavedNote is for operations that require committed current content. Hosts must
// hold Quiesce admission (or close the editor) across a later destructive mutation.
func (s *Session) SavedNote(ctx context.Context) (Note, error) {
	if err := s.Flush(ctx); err != nil {
		return Note{}, err
	}
	snapshot := s.Snapshot()
	if snapshot.State != Clean {
		return Note{}, errors.New("note has unsaved changes")
	}
	return snapshot.Note, nil
}
