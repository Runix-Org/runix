package shortcutform

import (
	"errors"
	"strings"

	"runix/internal/shortcuts"
)

type Choice struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Unavailable bool   `json:"unavailable"`
}

type Capabilities struct {
	Choices          []Choice
	PrivateSupported bool
	PrivateHint      string
	BrowserHint      string
	Groups           []Choice
	GroupsReady      bool
	GroupsHint       string
}

type Draft struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	BrowserID   string `json:"browser_id"`
	Private     bool   `json:"private"`
	GroupID     string `json:"group_id"`
}

type DeletionSnapshot struct {
	Active    bool   `json:"active"`
	Instance  uint64 `json:"instance"`
	Busy      bool   `json:"busy"`
	Name      string `json:"name"`
	Completed uint64 `json:"completed"`
}

type Snapshot struct {
	Active           bool              `json:"active"`
	Instance         uint64            `json:"instance"`
	Revision         uint64            `json:"revision"`
	Dirty            bool              `json:"dirty"`
	Busy             bool              `json:"busy"`
	Editing          bool              `json:"editing"`
	Name             string            `json:"name"`
	URL              string            `json:"url"`
	Description      string            `json:"description"`
	BrowserID        string            `json:"browser_id"`
	Private          bool              `json:"private"`
	GroupID          string            `json:"group_id"`
	Choices          []Choice          `json:"choices"`
	Groups           []Choice          `json:"groups"`
	GroupsReady      bool              `json:"groups_ready"`
	GroupHint        string            `json:"group_hint"`
	PrivateSupported bool              `json:"private_supported"`
	PrivateHint      string            `json:"private_hint"`
	BrowserHint      string            `json:"browser_hint"`
	Errors           map[string]string `json:"errors"`
	FirstInvalid     string            `json:"first_invalid"`
	SubmitSequence   uint64            `json:"submit_sequence"`
	Completed        uint64            `json:"completed"`
	Deletion         DeletionSnapshot  `json:"deletion"`
}

type State struct {
	snapshot   Snapshot
	baseline   Draft
	editTarget shortcuts.Shortcut
	touched    map[string]bool
	submitted  bool
}

func New() *State { return &State{} }

func (s *State) Snapshot() Snapshot {
	out := s.snapshot
	out.Choices = append(make([]Choice, 0, len(out.Choices)), out.Choices...)
	out.Groups = append(make([]Choice, 0, len(out.Groups)), out.Groups...)
	out.Errors = cloneErrors(out.Errors)
	if out.Errors == nil {
		out.Errors = make(map[string]string)
	}
	return out
}

func (s *State) Open(cap Capabilities) bool {
	return s.OpenGroup(shortcuts.GeneralGroupID, cap)
}

func (s *State) OpenGroup(groupID string, cap Capabilities) bool {
	if s.snapshot.Active || s.snapshot.Deletion.Active || s.snapshot.Deletion.Busy {
		return false
	}
	if groupID == "" {
		groupID = shortcuts.GeneralGroupID
	}
	s.snapshot.Instance++
	if s.snapshot.Instance == 0 {
		s.snapshot.Instance++
	}
	s.snapshot.Active, s.snapshot.Editing = true, false
	s.snapshot.Revision, s.snapshot.Busy = 1, false
	s.baseline, s.editTarget = Draft{GroupID: groupID}, shortcuts.Shortcut{}
	s.snapshot.Errors = make(map[string]string)
	s.snapshot.FirstInvalid = ""
	s.touched, s.submitted = make(map[string]bool), false
	s.applyDraft(s.baseline)
	s.applyCapabilities(cap)
	s.refreshValidation()
	return true
}

func (s *State) OpenEdit(item shortcuts.Shortcut, cap Capabilities) bool {
	if s.snapshot.Active || s.snapshot.Deletion.Active || s.snapshot.Deletion.Busy {
		return false
	}
	s.snapshot.Instance++
	if s.snapshot.Instance == 0 {
		s.snapshot.Instance++
	}
	s.snapshot.Active, s.snapshot.Editing = true, true
	s.snapshot.Revision, s.snapshot.Busy = 1, false
	s.editTarget = item
	s.baseline = Draft{
		Name: item.Name, URL: item.URL, Description: item.Description, BrowserID: item.BrowserID, Private: item.Private,
		GroupID: item.GroupID,
	}
	s.snapshot.Errors, s.snapshot.FirstInvalid = nil, ""
	s.touched, s.submitted = make(map[string]bool), false
	s.applyDraft(s.baseline)
	s.applyCapabilities(cap)
	s.refreshValidation()
	return true
}

func (s *State) EditTarget() (shortcuts.Shortcut, bool) {
	if !s.snapshot.Active || !s.snapshot.Editing {
		return shortcuts.Shortcut{}, false
	}
	return s.editTarget, true
}

func (s *State) OpenDelete(item shortcuts.Shortcut) bool {
	if s.snapshot.Deletion.Active || s.snapshot.Deletion.Busy || s.snapshot.Active {
		return false
	}
	d := &s.snapshot.Deletion
	d.Instance++
	if d.Instance == 0 {
		d.Instance++
	}
	d.Active, d.Busy, d.Name = true, false, item.Name
	s.editTarget = item
	return true
}

func (s *State) DeleteTarget(instance uint64) (shortcuts.Shortcut, bool) {
	if !s.snapshot.Deletion.Active || s.snapshot.Deletion.Instance != instance || s.snapshot.Deletion.Busy {
		return shortcuts.Shortcut{}, false
	}
	return s.editTarget, true
}

func (s *State) BeginDelete(instance uint64) (shortcuts.Shortcut, bool) {
	target, ok := s.DeleteTarget(instance)
	if !ok {
		return shortcuts.Shortcut{}, false
	}
	s.snapshot.Deletion.Active, s.snapshot.Deletion.Busy = false, true
	return target, true
}

func (s *State) CompleteDelete(instance uint64, err error) bool {
	d := &s.snapshot.Deletion
	if d.Instance != instance || !d.Busy {
		return false
	}
	d.Busy, d.Name = false, ""
	if err == nil {
		d.Completed++
	}
	return true
}

func (s *State) CancelDelete(instance uint64) bool {
	d := &s.snapshot.Deletion
	if !d.Active || d.Instance != instance || d.Busy {
		return false
	}
	d.Active, d.Name = false, ""
	return true
}

func (s *State) Edit(instance, revision uint64, draft Draft, cap Capabilities) bool {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return false
	}
	if s.snapshot.Name != draft.Name {
		s.touched["name"] = true
	}
	if s.snapshot.URL != draft.URL {
		s.touched["url"] = true
	}
	if s.snapshot.Description != draft.Description {
		s.touched["description"] = true
	}
	if s.snapshot.Private != draft.Private {
		s.touched["private"] = true
	}
	if draft.GroupID == "" {
		draft.GroupID = s.snapshot.GroupID
	}
	if s.snapshot.GroupID != draft.GroupID {
		s.touched["group"] = true
	}
	s.snapshot.Revision++
	s.applyDraft(draft)
	s.applyCapabilities(cap)
	s.refreshValidation()
	return true
}

func (s *State) BeginSubmit(instance, revision uint64, cap Capabilities) (Draft, bool) {
	if !s.matches(instance, revision) || s.snapshot.Busy {
		return Draft{}, false
	}
	s.applyCapabilities(cap)
	draft := s.draft()
	s.submitted = true
	s.refreshValidation()
	if len(s.snapshot.Errors) != 0 {
		s.snapshot.SubmitSequence++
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
			s.snapshot.SubmitSequence++
		}
		if errors.Is(err, shortcuts.ErrConflict) {
			message = "This shortcut changed or was deleted. Your changes have not been saved. " +
				"Go back and open the shortcut again."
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
	s.touched, s.submitted = nil, false
	return true
}

func (s *State) SetCapabilities(cap Capabilities) {
	if !s.snapshot.Active {
		return
	}
	storageMessage, hasStorageError := s.snapshot.Errors["storage"]
	s.applyCapabilities(cap)
	s.refreshValidation()
	if hasStorageError {
		s.snapshot.Errors["storage"] = storageMessage
		s.snapshot.FirstInvalid = firstField(s.snapshot.Errors)
	}
}

func (s *State) matches(instance, revision uint64) bool {
	return s.snapshot.Active && s.snapshot.Instance == instance && s.snapshot.Revision == revision
}

func (s *State) draft() Draft {
	return Draft{
		Name: s.snapshot.Name, URL: s.snapshot.URL, Description: s.snapshot.Description,
		BrowserID: s.snapshot.BrowserID, Private: s.snapshot.Private, GroupID: s.snapshot.GroupID,
	}
}

func (s *State) applyDraft(d Draft) {
	s.snapshot.Name, s.snapshot.URL, s.snapshot.Description = d.Name, d.URL, d.Description
	s.snapshot.BrowserID, s.snapshot.Private, s.snapshot.GroupID = d.BrowserID, d.Private, d.GroupID
	s.snapshot.Dirty = !sameSemanticDraft(d, s.baseline)
}

func sameSemanticDraft(a, b Draft) bool {
	return strings.TrimSpace(a.Name) == strings.TrimSpace(b.Name) &&
		strings.TrimSpace(a.URL) == strings.TrimSpace(b.URL) &&
		strings.TrimSpace(a.Description) == strings.TrimSpace(b.Description) &&
		a.BrowserID == b.BrowserID && a.Private == b.Private && a.GroupID == b.GroupID
}

func (s *State) applyCapabilities(cap Capabilities) {
	s.snapshot.Choices = append([]Choice(nil), cap.Choices...)
	s.snapshot.Groups = append([]Choice(nil), cap.Groups...)
	s.snapshot.GroupsReady, s.snapshot.GroupHint = cap.GroupsReady, cap.GroupsHint
	s.snapshot.PrivateSupported, s.snapshot.PrivateHint = cap.PrivateSupported, cap.PrivateHint
	s.snapshot.BrowserHint = cap.BrowserHint
}

func (s *State) refreshValidation() {
	validation := shortcuts.Validate(shortcuts.Shortcut{
		Name: s.snapshot.Name, URL: s.snapshot.URL, Description: s.snapshot.Description,
		BrowserID: s.snapshot.BrowserID, Private: s.snapshot.Private, GroupID: s.snapshot.GroupID,
	})
	if validation == nil {
		validation = make(map[string]string)
	}
	if s.snapshot.Private && !s.snapshot.PrivateSupported {
		validation["private"] = s.snapshot.PrivateHint
	}
	groupValid := false
	for _, choice := range s.snapshot.Groups {
		if choice.ID == s.snapshot.GroupID && !choice.Unavailable {
			groupValid = true
			break
		}
	}
	groupHint := ""
	if !s.snapshot.GroupsReady {
		groupHint = s.snapshot.GroupHint
		if groupHint == "" {
			groupHint = "Groups are not available. Try again before saving."
		}
		validation["group"] = groupHint
	} else if !groupValid {
		groupHint = "Choose an available group."
		validation["group"] = groupHint
	}
	s.snapshot.GroupHint = groupHint
	delete(validation, "group_id")
	errors := make(map[string]string)
	for field, message := range validation {
		if s.submitted || field == "group" || s.touched[field] {
			errors[field] = message
		}
	}
	s.snapshot.Errors = errors
	s.snapshot.FirstInvalid = firstField(errors)
}

func firstField(errors map[string]string) string {
	for _, field := range []string{"name", "url", "description", "group", "private", "storage"} {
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
