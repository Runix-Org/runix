package notifications

import "time"

// priority orders queued notifications for presentation. Equal priorities retain
// their original queue order through the sequence comparison in choose.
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

// choose selects the highest-priority queued record, breaking ties by arrival.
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

// schedule assigns the next queued notification without interrupting an equal
// or higher-priority active presentation.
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

func (s *Service) suppress() {
	if s.suppressed < ^uint64(0) {
		s.suppressed++
	}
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
