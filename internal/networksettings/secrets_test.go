package networksettings

import (
	"context"
	"errors"
	"sync"
)

type memorySecrets struct {
	mu          sync.Mutex
	values      map[string]string
	locked      bool
	unavailable bool
}

func (s *memorySecrets) Probe(context.Context) (bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unavailable {
		return false, false, errors.New("unavailable")
	}
	return true, s.locked, nil
}

func (s *memorySecrets) Get(_ context.Context, id string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unavailable {
		return "", false, errors.New("unavailable")
	}
	if s.locked {
		return "", false, errors.New("locked")
	}
	v, ok := s.values[id]
	return v, ok, nil
}

func (s *memorySecrets) Put(_ context.Context, id, _, _, password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unavailable || s.locked {
		return errors.New("unavailable")
	}
	if s.values == nil {
		s.values = map[string]string{}
	}
	s.values[id] = password
	return nil
}

func (s *memorySecrets) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unavailable || s.locked {
		return errors.New("unavailable")
	}
	delete(s.values, id)
	return nil
}
