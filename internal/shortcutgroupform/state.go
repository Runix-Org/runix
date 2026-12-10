// Package shortcutgroupform owns typed Shortcut Group drafts without Qt or persistence.
package shortcutgroupform

import (
	"errors"
	"maps"
	"strings"

	"runix/internal/shortcuts"
)

type Draft struct {
	Name            string `json:"name"`
	Icon            string `json:"icon"`
	ShowInRoot      bool   `json:"show_in_root"`
	IncludeInSearch bool   `json:"include_in_search"`
}

type Snapshot struct {
	Draft
	Active         bool              `json:"active"`
	Instance       uint64            `json:"instance"`
	Revision       uint64            `json:"revision"`
	Dirty          bool              `json:"dirty"`
	Busy           bool              `json:"busy"`
	Editing        bool              `json:"editing"`
	System         bool              `json:"system"`
	CanSubmit      bool              `json:"can_submit"`
	Errors         map[string]string `json:"errors"`
	FirstInvalid   string            `json:"first_invalid"`
	SubmitSequence uint64            `json:"submit_sequence"`
	Completed      uint64            `json:"completed"`
}

type State struct {
	snapshot    Snapshot
	baseline    Draft
	target      shortcuts.Group
	touchedName bool
	touchedIcon bool
	submitted   bool
}

func New() *State { return &State{} }

func (s *State) Snapshot() Snapshot {
	out := s.snapshot
	out.Errors = maps.Clone(out.Errors)
	if out.Errors == nil {
		out.Errors = make(map[string]string)
	}
	return out
}

func (s *State) Open() bool { return s.open(shortcuts.NewGroup(""), false) }

func (s *State) OpenEdit(group shortcuts.Group) bool {
	if group.ID == "" || group.Revision < 1 || shortcuts.ValidateGroup(group) != nil {
		return false
	}
	return s.open(group, true)
}

func (s *State) open(group shortcuts.Group, editing bool) bool {
	if s.snapshot.Active {
		return false
	}
	instance := s.snapshot.Instance + 1
	if instance == 0 {
		instance++
	}
	s.snapshot = Snapshot{
		Draft: Draft{
			Name: group.Name, Icon: group.Icon, ShowInRoot: group.ShowInRoot,
			IncludeInSearch: group.IncludeInSearch,
		},
		Active: true, Instance: instance, Revision: 1, Editing: editing, System: group.System,
		Completed: s.snapshot.Completed, SubmitSequence: s.snapshot.SubmitSequence,
	}
	s.baseline, s.target = s.snapshot.Draft, group
	s.touchedName, s.touchedIcon, s.submitted = false, false, false
	s.refresh()
	return true
}

func (s *State) Edit(instance, revision uint64, draft Draft) bool {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return false
	}
	// General's name is not an editable field, including for non-visual callers.
	if s.snapshot.System && draft.Name != s.baseline.Name {
		return false
	}
	s.touchedName = s.touchedName || draft.Name != s.snapshot.Name
	s.touchedIcon = s.touchedIcon || draft.Icon != s.snapshot.Icon
	s.snapshot.Draft = draft
	s.snapshot.Revision++
	s.refresh()
	return true
}

func (s *State) BeginSubmit(instance, revision uint64) (shortcuts.Group, bool) {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return shortcuts.Group{}, false
	}
	s.submitted = true
	s.refresh()
	if len(s.snapshot.Errors) != 0 {
		s.snapshot.SubmitSequence++
		return shortcuts.Group{}, false
	}
	if s.snapshot.Editing && !s.snapshot.Dirty {
		return shortcuts.Group{}, false
	}
	s.snapshot.Busy, s.snapshot.CanSubmit = true, false
	return s.group(), true
}

func (s *State) Complete(instance, revision uint64, err error) bool {
	if !s.matches(instance, revision) || !s.snapshot.Busy {
		return false
	}
	s.snapshot.Busy = false
	if err == nil {
		s.snapshot.Active, s.snapshot.CanSubmit, s.snapshot.Dirty = false, false, false
		s.snapshot.Completed++
		s.snapshot.Errors, s.snapshot.FirstInvalid = nil, ""
		return true
	}
	s.refresh()
	field, message := "storage", "Could not save the group. Try again."
	switch {
	case errors.Is(err, shortcuts.ErrDuplicateName):
		field, message = "name", "A group with this name already exists."
		s.snapshot.SubmitSequence++
	case errors.Is(err, shortcuts.ErrConflict):
		message = "This group changed or was deleted. Your changes have not been saved. " +
			"Go back and open the group again."
	}
	s.snapshot.Errors[field], s.snapshot.FirstInvalid = message, field
	return true
}

func (s *State) Discard(instance, revision uint64) bool {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return false
	}
	s.snapshot.Active, s.snapshot.CanSubmit, s.snapshot.Dirty = false, false, false
	s.snapshot.Errors, s.snapshot.FirstInvalid = nil, ""
	return true
}

func (s *State) matches(instance, revision uint64) bool {
	return s.snapshot.Active && s.snapshot.Instance == instance && s.snapshot.Revision == revision
}

func (s *State) group() shortcuts.Group {
	group := s.target
	group.Name, group.Icon = s.snapshot.Name, s.snapshot.Icon
	group.ShowInRoot, group.IncludeInSearch = s.snapshot.ShowInRoot, s.snapshot.IncludeInSearch
	return group
}

func (s *State) refresh() {
	draft, baseline := s.snapshot.Draft, s.baseline
	draft.Name, baseline.Name = strings.TrimSpace(draft.Name), strings.TrimSpace(baseline.Name)
	s.snapshot.Dirty = draft != baseline
	validation := shortcuts.ValidateGroup(s.group())
	s.snapshot.CanSubmit = s.snapshot.Active && !s.snapshot.Busy && len(validation) == 0 &&
		(!s.snapshot.Editing || s.snapshot.Dirty)
	s.snapshot.Errors, s.snapshot.FirstInvalid = make(map[string]string), ""
	for _, field := range []string{"name", "icon"} {
		if validation[field] == "" || !s.submitted && (field != "name" || !s.touchedName) &&
			(field != "icon" || !s.touchedIcon) {
			continue
		}
		s.snapshot.Errors[field] = validation[field]
		if s.snapshot.FirstInvalid == "" {
			s.snapshot.FirstInvalid = field
		}
	}
}
