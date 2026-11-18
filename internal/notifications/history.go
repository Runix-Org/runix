package notifications

import (
	"sort"
	"strings"
)

type Filter struct {
	Severity Severity
	Unread   bool
	Source   string
	Search   string
}

// Query returns matching retained entries newest first. Search is literal and case-insensitive.
func (s *Service) Query(filter Filter) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	needle := strings.ToLower(filter.Search)
	out := make([]Entry, 0, len(s.history))
	for _, id := range s.history {
		r := s.records[id]
		if r == nil || !r.retained || (filter.Severity != "" && r.entry.Severity != filter.Severity) ||
			(filter.Unread && r.entry.Read) || (filter.Source != "" && r.entry.Source != filter.Source) {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(r.entry.Title), needle) &&
			!strings.Contains(strings.ToLower(r.entry.Message), needle) &&
			!strings.Contains(strings.ToLower(r.entry.Source), needle) &&
			!strings.Contains(strings.ToLower(r.entry.Code), needle) {
			continue
		}
		e := r.entry
		e.Progress = cloneProgress(e.Progress)
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (s *Service) MarkAllRead() {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, id := range s.history {
		if r := s.records[id]; r != nil && r.retained && !r.entry.Read {
			r.entry.Read = true
			s.persistEntry(r)
			changed = true
		}
	}
	if changed {
		s.signal()
	}
}

func (s *Service) Delete(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.persistDelete(id)
	r := s.records[id]
	if r == nil || !r.retained {
		return
	}
	s.history = removeID(s.history, id)
	r.retained = false
	s.collect(r)
	s.signal()
}

func (s *Service) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.persistClear()
	if len(s.history) == 0 {
		return
	}
	for _, id := range s.history {
		if r := s.records[id]; r != nil {
			r.retained = false
			s.collect(r)
		}
	}
	s.history = nil
	s.signal()
}

func removeID(ids []uint64, id uint64) []uint64 {
	for i, candidate := range ids {
		if candidate == id {
			return append(ids[:i], ids[i+1:]...)
		}
	}
	return ids
}
