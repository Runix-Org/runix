package shortcutform

import "runix/internal/shortcuts"

type Choice struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Unavailable bool   `json:"unavailable"`
}

type Capabilities struct {
	Choices          []Choice
	PrivateSupported bool
	PrivateHint      string
}

type Draft struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	BrowserID   string `json:"browser_id"`
	Private     bool   `json:"private"`
}

type Snapshot struct {
	Active           bool              `json:"active"`
	Instance         uint64            `json:"instance"`
	Revision         uint64            `json:"revision"`
	Dirty            bool              `json:"dirty"`
	Busy             bool              `json:"busy"`
	Name             string            `json:"name"`
	URL              string            `json:"url"`
	Description      string            `json:"description"`
	BrowserID        string            `json:"browser_id"`
	Private          bool              `json:"private"`
	Choices          []Choice          `json:"choices"`
	PrivateSupported bool              `json:"private_supported"`
	PrivateHint      string            `json:"private_hint"`
	Errors           map[string]string `json:"errors"`
	FirstInvalid     string            `json:"first_invalid"`
	Completed        uint64            `json:"completed"`
}

type State struct {
	snapshot Snapshot
	baseline Draft
}

func New() *State { return &State{} }

func (s *State) Snapshot() Snapshot {
	out := s.snapshot
	out.Choices = append(make([]Choice, 0, len(out.Choices)), out.Choices...)
	out.Errors = cloneErrors(out.Errors)
	if out.Errors == nil {
		out.Errors = make(map[string]string)
	}
	return out
}

func (s *State) Open(cap Capabilities) bool {
	if s.snapshot.Active {
		return false
	}
	s.snapshot.Instance++
	if s.snapshot.Instance == 0 {
		s.snapshot.Instance++
	}
	s.snapshot.Active = true
	s.snapshot.Revision = 1
	s.snapshot.Busy = false
	s.snapshot.Errors = make(map[string]string)
	s.snapshot.FirstInvalid = ""
	s.applyDraft(s.baseline)
	s.applyCapabilities(cap)
	return true
}

func (s *State) Edit(instance, revision uint64, draft Draft, cap Capabilities) bool {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return false
	}
	s.snapshot.Revision++
	s.applyDraft(draft)
	s.applyCapabilities(cap)
	s.snapshot.Errors = nil
	s.snapshot.FirstInvalid = ""
	return true
}

func (s *State) BeginSubmit(instance, revision uint64, cap Capabilities) (Draft, bool) {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return Draft{}, false
	}
	s.applyCapabilities(cap)
	draft := s.draft()
	validation := shortcuts.Validate(shortcuts.Shortcut{
		Name: draft.Name, URL: draft.URL, Description: draft.Description,
		BrowserID: draft.BrowserID, Private: draft.Private,
	})
	if len(validation) != 0 {
		s.snapshot.Errors = validation
		s.snapshot.FirstInvalid = firstField(validation)
		return Draft{}, false
	}
	if draft.Private && !cap.PrivateSupported {
		s.snapshot.Errors = map[string]string{"private": cap.PrivateHint}
		s.snapshot.FirstInvalid = "private"
		return Draft{}, false
	}
	s.snapshot.Busy = true
	s.snapshot.Errors = nil
	s.snapshot.FirstInvalid = ""
	return draft, true
}

func (s *State) Complete(instance, revision uint64, err error, duplicate bool) bool {
	if !s.matches(instance, revision) || !s.snapshot.Busy {
		return false
	}
	s.snapshot.Busy = false
	if err != nil {
		field := "storage"
		message := "Could not save the shortcut."
		if duplicate {
			field, message = "name", "A shortcut with this name already exists."
		}
		s.snapshot.Errors = map[string]string{field: message}
		s.snapshot.FirstInvalid = field
		return true
	}
	s.snapshot.Active = false
	s.snapshot.Completed++
	s.snapshot.Errors = nil
	s.snapshot.FirstInvalid = ""
	return true
}

func (s *State) Discard(instance, revision uint64) bool {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return false
	}
	s.snapshot.Active = false
	s.snapshot.Errors = nil
	s.snapshot.FirstInvalid = ""
	return true
}

func (s *State) SetCapabilities(cap Capabilities) {
	if s.snapshot.Active {
		s.applyCapabilities(cap)
	}
}

func (s *State) matches(instance, revision uint64) bool {
	return s.snapshot.Active && s.snapshot.Instance == instance && s.snapshot.Revision == revision
}

func (s *State) draft() Draft {
	return Draft{
		Name: s.snapshot.Name, URL: s.snapshot.URL, Description: s.snapshot.Description,
		BrowserID: s.snapshot.BrowserID, Private: s.snapshot.Private,
	}
}

func (s *State) applyDraft(d Draft) {
	s.snapshot.Name, s.snapshot.URL, s.snapshot.Description = d.Name, d.URL, d.Description
	s.snapshot.BrowserID, s.snapshot.Private = d.BrowserID, d.Private
	s.snapshot.Dirty = d != s.baseline
}

func (s *State) applyCapabilities(cap Capabilities) {
	s.snapshot.Choices = append([]Choice(nil), cap.Choices...)
	s.snapshot.PrivateSupported, s.snapshot.PrivateHint = cap.PrivateSupported, cap.PrivateHint
}

func firstField(errors map[string]string) string {
	for _, field := range []string{"name", "url", "description", "private", "storage"} {
		if errors[field] != "" {
			return field
		}
	}
	return ""
}

func cloneErrors(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}
