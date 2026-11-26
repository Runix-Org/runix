package usage

import (
	"context"
	"errors"
	"fmt"

	"runix/internal/launchable"
)

const sessionLearningDeleteQueueSize = 32

func (s *Session) QueryPreferences() *LearningSnapshot {
	return s.learningView.Load()
}

func (s *Session) LearnQuery(selection QuerySelection) (uint64, error) {
	return s.learnQuery(selection, 0)
}

func (s *Session) learnQuery(selection QuerySelection, revision uint64) (uint64, error) {
	s.learningAdmission.Lock()
	defer s.learningAdmission.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, ErrClosed
	}
	if s.learning == nil {
		s.mu.Unlock()
		err := ErrLearningUnknown
		s.setLearningAdmissionWarning("Query preferences could not be saved because storage is not ready.", err)
		return 0, err
	}
	learning := s.learning
	s.mu.Unlock()
	var id uint64
	var err error
	if revision == 0 {
		id, err = learning.Select(selection)
	} else {
		id, err = learning.admitWork(learningSelect,
			QueryOperation{Selection: selection, Identity: selection.Identity},
			func(ctx context.Context, store learningStore) (*QueryPreferences, error) {
				s.mu.Lock()
				blocked := s.rankingBlockedLocked(selection.Identity, revision)
				s.mu.Unlock()
				if blocked {
					return nil, nil
				}
				return store.SelectQueryPreference(ctx, selection)
			}, nil)
	}
	if err != nil {
		s.setLearningAdmissionWarning(
			"Query preferences could not be saved. Check the state database and restart runix.", err)
	} else {
		s.mu.Lock()
		if id > s.learningNextID {
			s.learningNextID = id
		}
		s.mu.Unlock()
	}
	return id, err
}

// ForgetQueryPreferences accepts deletion before storage opens and while other
// mutations are pending. Its bounded in-memory queue is drained once the shared
// Store is available; failures are reported and are never replayed.
func (s *Session) ForgetQueryPreferences(identity launchable.Identity) (uint64, error) {
	s.learningAdmission.Lock()
	defer s.learningAdmission.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, ErrClosed
	}
	if !validIdentity(identity) {
		s.mu.Unlock()
		err := errors.New("query preferences need a provider and a nonempty item ID")
		s.setLearningAdmissionWarning("Query preferences could not be cleared. Check the selected shortcut.", err)
		return 0, err
	}
	if s.learning == nil && s.learningUnavailable {
		s.mu.Unlock()
		err := ErrLearningUnknown
		s.setLearningAdmissionWarning("Query preferences could not be cleared because storage is unavailable.", err)
		return 0, err
	}
	if s.learningNextID == ^uint64(0) {
		s.mu.Unlock()
		err := ErrLearningBusy
		s.setLearningAdmissionWarning("Query preferences could not be cleared. Restart runix before trying again.", err)
		return 0, err
	}
	s.learningNextID++
	id := s.learningNextID
	if s.learning == nil {
		if len(s.learningDeletes) == sessionLearningDeleteQueueSize {
			s.learningNextID--
			s.mu.Unlock()
			err := ErrLearningBusy
			s.setLearningAdmissionWarning(
				"Query preferences could not be cleared. Check the state database and try again.", err)
			return 0, err
		}
		s.learningDeletes = append(s.learningDeletes, pendingLearningDelete{id: id, identity: identity})
		s.mu.Unlock()
		return id, nil
	}
	learning := s.learning
	s.mu.Unlock()
	operationID, err := learning.deleteWithID(id, identity)
	if err != nil {
		s.setLearningAdmissionWarning(
			"Query preferences could not be cleared. Check the state database and try again.", err)
	}
	return operationID, err
}

func (s *Session) ClearQueryPreferences() (uint64, error) {
	s.learningAdmission.Lock()
	defer s.learningAdmission.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, ErrClosed
	}
	if s.learning == nil {
		s.mu.Unlock()
		err := ErrLearningUnknown
		s.setLearningAdmissionWarning("Query preferences could not be cleared because storage is not ready.", err)
		return 0, err
	}
	learning := s.learning
	s.mu.Unlock()
	id, err := learning.Clear()
	if err != nil {
		s.setLearningAdmissionWarning(
			"Query preferences could not be cleared. Check the state database and try again.", err)
	} else {
		s.mu.Lock()
		if id > s.learningNextID {
			s.learningNextID = id
		}
		s.mu.Unlock()
	}
	return id, err
}

func (s *Session) attachLearning(store learningStore) {
	s.learningAdmission.Lock()
	defer s.learningAdmission.Unlock()
	ready := make(chan struct{})
	var learning *Learning
	learning = newLearning(store, func() {
		<-ready
		snapshot := learning.Snapshot()
		s.mu.Lock()
		s.learningView.Store(snapshot)
		var warning string
		s.publishRankingKnownLocked()
		if snapshot.loadErr != nil {
			warning = "Query preferences could not be loaded. Check the state database and restart runix. " +
				snapshot.loadErr.Error()
		}
		if snapshot.writeErr != nil {
			if warning != "" {
				warning += " "
			}
			warning += "Query preferences could not be saved. Check the state database and try again. " +
				snapshot.writeErr.Error()
		}
		s.learningWarning = warning
		s.publishLocked()
		cb := s.changed
		s.mu.Unlock()
		if cb != nil {
			cb()
		}
	})
	s.mu.Lock()
	learning.mu.Lock()
	for _, deletion := range s.learningDeletes {
		if deletion.id > learning.nextID {
			learning.nextID = deletion.id
		}
	}
	learning.mu.Unlock()
	s.learning = learning
	s.learningUnavailable = false
	pending := append([]pendingLearningDelete(nil), s.learningDeletes...)
	s.learningDeletes = nil
	s.mu.Unlock()
	close(ready)
	for _, deletion := range pending {
		if _, err := learning.deleteWithID(deletion.id, deletion.identity); err != nil {
			s.setLearningAdmissionWarning(
				"Query preferences could not be cleared. Check the state database and try again.", err)
		}
	}
}

func (s *Session) setLearningAdmissionWarning(text string, err error) {
	if err != nil {
		text = fmt.Sprintf("%s %v", text, err)
	}
	s.mu.Lock()
	s.learningAdmissionWarning = text
	s.publishLocked()
	cb := s.changed
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (s *Session) setLearningWarning(text string, err error) {
	if err != nil {
		text = fmt.Sprintf("%s %v", text, err)
	}
	s.mu.Lock()
	s.learningWarning = text
	s.publishLocked()
	cb := s.changed
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func closeLearning(learning *Learning) {
	if learning == nil {
		return
	}
	if err := learning.Close(context.Background()); err != nil {
		<-learning.done
	}
}
