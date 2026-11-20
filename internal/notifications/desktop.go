package notifications

const desktopQueueLimit = 32

// DesktopEvent captures the delivery decision at publication, not when I/O runs.
// Revision is independent of action revisions and is never persisted.
type DesktopEvent struct {
	ID, Revision uint64
}

// DesktopEvents has one optional desktop-channel consumer. It is independent of
// the GUI change stream; changing visibility never replays retained history.
func (s *Service) DesktopEvents() <-chan DesktopEvent { return s.desktopEvents }

// DesktopEntry rejects superseded publications and removed history. Current
// visibility is deliberately irrelevant: it was captured by publishDesktop.
func (s *Service) DesktopEntry(event DesktopEvent) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[event.ID]
	if s.closed || r == nil || !r.desktopEligible || r.desktopRevision != event.Revision ||
		(!r.retained && r.entry.Persistence != Ephemeral) {
		return Entry{}, false
	}
	return cloneEntry(r.entry), true
}

// publishDesktop runs under the service lock. Queue pressure drops only channel
// presentation work, never internal history or operation ownership.
func (s *Service) publishDesktop(r *record, background bool) {
	r.desktopRevision++
	r.desktopEligible = s.options.Desktop && !s.visible && !r.operation &&
		(r.entry.Severity == Warning || r.entry.Severity == Error ||
			(background && (r.entry.Severity == Info || r.entry.Severity == Success)))
	// Compact the bounded queue without allocating and without stealing GUI work.
	// A concurrent desktop consumer may already hold an older token; resolution
	// rejects that token after this publication.
	var pending [desktopQueueLimit]DesktopEvent
	count := 0
	for {
		select {
		case event := <-s.desktopEvents:
			if event.ID != r.entry.ID {
				pending[count] = event
				count++
			}
		default:
			goto drained
		}
	}

drained:
	start := 0
	if r.desktopEligible && count == len(pending) {
		start = 1
	}
	for _, event := range pending[start:count] {
		s.desktopEvents <- event
	}
	if r.desktopEligible {
		s.desktopEvents <- DesktopEvent{ID: r.entry.ID, Revision: r.desktopRevision}
	}
}
