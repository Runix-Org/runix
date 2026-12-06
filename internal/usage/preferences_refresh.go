package usage

import "context"

// RefreshPreferences reloads externally committed DATA preference changes through
// the existing worker. It neither writes preferences nor resets operation IDs.
func (s *Session) RefreshPreferences() {
	s.mu.Lock()
	preferences := s.preferences
	closed := s.closed
	s.mu.Unlock()
	if preferences == nil || closed {
		return
	}
	select {
	case preferences.refresh <- struct{}{}:
	default:
	}
}

func (p *Preferences) reload(root context.Context, store PreferenceStorage) {
	ctx, cancel := context.WithTimeout(root, operationTimeout)
	defer cancel()
	order, favoriteErr := store.LoadFavorites(ctx)
	records, aliasErr := store.LoadAliases(ctx)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	next := *p.view.Load()
	next.err = favoriteErr
	if favoriteErr == nil {
		next.setOrder(order)
		next.known = true
	}
	aliases := *next.Aliases()
	aliases.err = aliasErr
	if aliasErr == nil {
		aliases.setRecords(records)
		aliases.known = true
	}
	next.aliases = &aliases
	p.view.Store(&next)
	p.mu.Unlock()
	p.notify()
}
