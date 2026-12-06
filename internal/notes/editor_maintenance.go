package notes

// MaintenanceReady reports whether editor work is clean and no new work is paused or closing.
func (e *Editors) MaintenanceReady() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.paused || e.closed || e.preparations != 0 {
		return false
	}
	for _, session := range e.sessions {
		if session.closed || session.exiting || session.sequence != session.acknowledged || session.running != nil ||
			session.state == Dirty || session.state == Saving || session.state == SaveError ||
			len(session.preparations) != 0 {
			return false
		}
	}
	return true
}
