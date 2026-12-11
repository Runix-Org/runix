package notifications

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	"runix/internal/search"
)

type Filter struct {
	Severity Severity
	Unread   bool
	Source   string
	Search   string
}

// Query returns matching retained entries newest first.
func (s *Service) Query(filter Filter) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	needle := strings.ToLower(filter.Search)
	eligible := make([]Entry, 0, len(s.history))
	for _, id := range s.history {
		r := s.records[id]
		if r == nil || !r.retained || (filter.Severity != "" && r.entry.Severity != filter.Severity) ||
			(filter.Unread && r.entry.Read) || (filter.Source != "" && r.entry.Source != filter.Source) {
			continue
		}
		eligible = append(eligible, cloneEntry(r.entry))
	}
	matched := make(map[string]struct{}, len(eligible))
	if needle != "" && len(eligible) != 0 {
		records := make([]search.Record, 0, len(eligible))
		for _, entry := range eligible {
			records = append(records, search.Record{
				ID: strconv.FormatUint(entry.ID, 10), Title: entry.Title,
				Fields: []search.Field{
					{Kind: search.FieldName, Value: entry.Title},
					{Kind: search.FieldComment, Value: entry.Message},
					{Kind: search.FieldSubtitle, Value: entry.Source},
					{Kind: search.FieldKeyword, Value: entry.Code},
				},
			})
		}
		policy := search.DefaultPolicy()
		policy.ResultLimit = len(records)
		for _, record := range search.NewIndex(records, policy).Search(context.Background(), filter.Search) {
			matched[record.ID] = struct{}{}
		}
	}
	out := make([]Entry, 0, len(eligible))
	for _, entry := range eligible {
		_, indexedMatch := matched[strconv.FormatUint(entry.ID, 10)]
		// Preserve literal substring queries (including punctuation-only codes) alongside token search.
		literalMatch := needle != "" && (strings.Contains(strings.ToLower(entry.Title), needle) ||
			strings.Contains(strings.ToLower(entry.Message), needle) ||
			strings.Contains(strings.ToLower(entry.Source), needle) ||
			strings.Contains(strings.ToLower(entry.Code), needle))
		if needle == "" || indexedMatch || literalMatch {
			out = append(out, entry)
		}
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
			bumpRevision(&r.entry)
			s.persistEntry(r)
			changed = true
		}
	}
	if changed {
		s.signal()
	}
}

// DeleteHistory removes one retained entry only after its durable delete succeeds.
func (s *Service) DeleteHistory(ctx context.Context, id uint64) error {
	return s.mutateHistory(ctx, []uint64{id})
}

// ClearHistory removes the entries present when the call starts. Live operations continue.
func (s *Service) ClearHistory(ctx context.Context) error {
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	if p := s.persistence; p != nil {
		select {
		case <-p.loaded:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	ids := append([]uint64(nil), s.history...)
	s.mu.Unlock()
	return s.mutateHistoryLocked(ctx, ids)
}

func (s *Service) mutateHistory(ctx context.Context, ids []uint64) error {
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	return s.mutateHistoryLocked(ctx, ids)
}

func (s *Service) mutateHistoryLocked(ctx context.Context, ids []uint64) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p := s.persistence; p != nil {
		select {
		case <-p.loaded:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.persistence == nil && s.Unsaved() {
		return errors.New("notification history is unsaved")
	}
	if p := s.persistence; p != nil {
		if err := s.persistMutation(ctx, Mutation{Delete: ids}); err != nil {
			return err
		}
	}
	s.mu.Lock()
	changed := false
	for _, id := range ids {
		r := s.records[id]
		if r == nil || !r.retained {
			continue
		}
		s.history = removeID(s.history, id)
		r.retained = false
		s.collect(r)
		changed = true
	}
	if changed {
		s.signal()
	}
	s.mu.Unlock()
	s.releaseDeleted(ids)
	return nil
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
