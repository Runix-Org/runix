package notificationview

// OpenDetails prepares the exact retained desktop delivery for a subsequent QML
// open. It never marks the entry read; QML does that only after actual opening.
func (a *Adapter) OpenDetails(id, revision uint64) bool {
	if a.stopped {
		return false
	}
	entry, available, retained := a.service.Detail(id)
	if !available || !retained || entry.ActionRevision != revision {
		return false
	}
	a.viewed = &entry
	a.refresh()
	return true
}
