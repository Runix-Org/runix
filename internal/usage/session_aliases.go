package usage

import "runix/internal/launchable"

// Aliases returns the latest immutable committed alias view, independent of discovery and Favorites readiness.
func (s *Session) Aliases() *AliasSnapshot { return s.preferencesView.Load().Aliases() }

func (s *Session) aliasPreferences() (*Preferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if s.preferences == nil {
		return nil, ErrAliasesUnknown
	}
	return s.preferences, nil
}

// SetAlias returns an operation ID only after admission, never an optimistic durability claim.
func (s *Session) SetAlias(id launchable.Identity, text string) (uint64, error) {
	preferences, err := s.aliasPreferences()
	if err != nil {
		return 0, err
	}
	return preferences.SetAlias(id, text)
}

func (s *Session) RemoveAlias(id launchable.Identity) (uint64, error) {
	preferences, err := s.aliasPreferences()
	if err != nil {
		return 0, err
	}
	return preferences.RemoveAlias(id)
}

func aliasPreferenceWarning(snapshot *AliasSnapshot) string {
	if err := snapshot.Operation().Err; err != nil {
		return "Aliases could not be saved. Check the state database and try again. " + err.Error()
	}
	if err := snapshot.Err(); !snapshot.Known() && err != nil {
		return "Aliases could not be loaded. Check the state database and restart runix. " + err.Error()
	}
	return ""
}
