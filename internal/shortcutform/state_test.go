package shortcutform

import (
	"errors"
	"testing"

	"runix/internal/shortcuts"

	"github.com/stretchr/testify/suite"
)

type StateSuite struct{ suite.Suite }

func TestStateSuite(t *testing.T) { suite.Run(t, new(StateSuite)) }

func groupCapabilities() Capabilities {
	return Capabilities{
		Groups: []Choice{{ID: shortcuts.GeneralGroupID}, {ID: "custom-group"}}, GroupsReady: true,
	}
}

func (s *StateSuite) TestLifecycleAndStaleCompletion() {
	state := New()
	cap := groupCapabilities()
	cap.PrivateSupported = true
	s.True(state.Open(cap))
	before := state.Snapshot()
	draft := Draft{Name: "Example", URL: "https://example.test", GroupID: shortcuts.GeneralGroupID}
	s.True(state.Edit(before.Instance, before.Revision, draft, cap))
	snapshot := state.Snapshot()
	draftValue, ok := state.BeginSubmit(snapshot.Instance, snapshot.Revision, cap)
	s.True(ok)
	s.Equal(shortcuts.GeneralGroupID, draftValue.GroupID)
	s.Equal(draft, draftValue)
	s.False(state.Discard(snapshot.Instance, snapshot.Revision))
	_, ok = state.BeginSubmit(snapshot.Instance, snapshot.Revision, cap)
	s.False(ok)
	s.False(state.Complete(snapshot.Instance, snapshot.Revision-1, nil, false))
	s.True(state.Complete(snapshot.Instance, snapshot.Revision, errors.New("write failed"), false))
	snapshot = state.Snapshot()
	s.True(snapshot.Active)
	s.Equal(draft.Name, snapshot.Name)
	s.Equal("Could not save the shortcut.", snapshot.Errors["storage"])
}

func (s *StateSuite) TestSemanticDirtyReturnsToBaselineAndKeepsDraftSpelling() {
	state := New()
	item := shortcuts.Shortcut{
		GroupID: shortcuts.GeneralGroupID, Name: " Name ", URL: " https://example.test ", Description: " note ",
	}
	s.Require().True(state.OpenEdit(item, groupCapabilities()))
	snapshot := state.Snapshot()
	draft := Draft{Name: "Name", URL: "https://example.test", Description: "note"}
	s.Require().True(state.Edit(snapshot.Instance, snapshot.Revision, draft, groupCapabilities()))
	s.False(state.Snapshot().Dirty)
	s.Equal(draft.Name, state.Snapshot().Name)
	draft.Name = "Renamed"
	snapshot = state.Snapshot()
	s.Require().True(state.Edit(snapshot.Instance, snapshot.Revision, draft, groupCapabilities()))
	s.True(state.Snapshot().Dirty)
	draft.Name = " Name "
	snapshot = state.Snapshot()
	s.Require().True(state.Edit(snapshot.Instance, snapshot.Revision, draft, groupCapabilities()))
	s.False(state.Snapshot().Dirty)
}

func (s *StateSuite) TestPendingAdmissionFailureRetryAndStaleCompletion() {
	state := New()
	s.Require().True(state.Open(groupCapabilities()))
	snapshot := state.Snapshot()
	draft := Draft{Name: "Example", URL: "https://example.test", GroupID: shortcuts.GeneralGroupID}
	s.Require().True(state.Edit(snapshot.Instance, snapshot.Revision, draft, groupCapabilities()))
	snapshot = state.Snapshot()
	_, ok := state.BeginSubmit(snapshot.Instance, snapshot.Revision, groupCapabilities())
	s.Require().True(ok)
	s.False(state.Discard(snapshot.Instance, snapshot.Revision))
	_, ok = state.BeginSubmit(snapshot.Instance, snapshot.Revision, groupCapabilities())
	s.False(ok)
	s.True(state.Complete(snapshot.Instance, snapshot.Revision, errors.New("storage unavailable"), false))
	snapshot = state.Snapshot()
	s.True(snapshot.Active)
	s.Equal(draft, state.draft())
	s.NotEmpty(snapshot.Errors["storage"])
	_, ok = state.BeginSubmit(snapshot.Instance, snapshot.Revision, groupCapabilities())
	s.True(ok)
	s.False(state.Complete(snapshot.Instance, snapshot.Revision-1, nil, false))
	s.True(state.Complete(snapshot.Instance, snapshot.Revision, nil, false))
	s.False(state.Snapshot().Active)
}

func (s *StateSuite) TestUnsupportedPrivateRetainsIntentAndCanBeCleared() {
	state := New()
	cap := groupCapabilities()
	cap.PrivateSupported = true
	s.True(state.Open(cap))
	draft := Draft{Name: "Example", URL: "https://example.test", Private: true}
	s.True(state.Edit(1, 1, draft, cap))
	unsupported := groupCapabilities()
	unsupported.PrivateHint = "Private mode is not available."
	_, ok := state.BeginSubmit(1, 2, unsupported)
	s.False(ok)
	snapshot := state.Snapshot()
	s.True(snapshot.Private)
	s.Equal("private", snapshot.FirstInvalid)
	s.Equal(unsupported.PrivateHint, snapshot.Errors["private"])
	draft.Private = false
	s.True(state.Edit(1, 2, draft, unsupported))
	_, ok = state.BeginSubmit(1, 3, unsupported)
	s.True(ok)
}

func (s *StateSuite) TestSharedValidationAndDuplicateFocus() {
	state := New()
	s.True(state.Open(groupCapabilities()))
	draft := Draft{Name: " ", URL: "not a URL"}
	s.True(state.Edit(1, 1, draft, groupCapabilities()))
	_, ok := state.BeginSubmit(1, 2, groupCapabilities())
	s.False(ok)
	snapshot := state.Snapshot()
	s.Equal("name", snapshot.FirstInvalid)
	s.NotEmpty(snapshot.Errors["name"])
	draft = Draft{Name: "Example", URL: "https://example.test"}
	s.True(state.Edit(1, 2, draft, groupCapabilities()))
	_, ok = state.BeginSubmit(1, 3, groupCapabilities())
	s.True(ok)
	s.True(state.Complete(1, 3, errors.New("duplicate"), true))
	snapshot = state.Snapshot()
	s.Equal("name", snapshot.FirstInvalid)
	s.True(snapshot.Active)
}

func (s *StateSuite) TestTouchedValidationAndSubmissionFocusSequence() {
	state := New()
	cap := groupCapabilities()
	s.True(state.Open(cap))
	first := state.Snapshot()
	s.Empty(first.Errors)
	urlOnly := Draft{Name: "", URL: "not a URL"}
	s.True(state.Edit(first.Instance, first.Revision, urlOnly, cap))
	snapshot := state.Snapshot()
	s.NotEmpty(snapshot.Errors["url"])
	s.Empty(snapshot.Errors["name"])
	corrected := Draft{Name: "", URL: "https://example.test"}
	s.True(state.Edit(snapshot.Instance, snapshot.Revision, corrected, cap))
	snapshot = state.Snapshot()
	s.Empty(snapshot.Errors["url"])
	_, ok := state.BeginSubmit(snapshot.Instance, snapshot.Revision, cap)
	s.False(ok)
	snapshot = state.Snapshot()
	s.Equal("name", snapshot.FirstInvalid)
	sequence := snapshot.SubmitSequence
	_, ok = state.BeginSubmit(snapshot.Instance, snapshot.Revision, cap)
	s.False(ok)
	s.Equal(sequence+1, state.Snapshot().SubmitSequence)
	s.True(state.Discard(snapshot.Instance, snapshot.Revision))
	s.True(state.Open(cap))
	s.Empty(state.Snapshot().Errors)
}

func (s *StateSuite) TestURLPrecedesDescriptionInSharedValidation() {
	state := New()
	s.True(state.Open(groupCapabilities()))
	draft := Draft{Name: "Example", URL: "ftp://example.test", Description: "two\nlines"}
	s.True(state.Edit(1, 1, draft, groupCapabilities()))
	snapshot := state.Snapshot()
	_, ok := state.BeginSubmit(snapshot.Instance, snapshot.Revision, groupCapabilities())
	s.False(ok)
	snapshot = state.Snapshot()
	s.Equal("url", snapshot.FirstInvalid)
	s.NotEmpty(snapshot.Errors["url"])
	s.NotEmpty(snapshot.Errors["description"])
}

func (s *StateSuite) TestSuccessCountsOnlyCommittedCreates() {
	state := New()
	cap := groupCapabilities()
	s.True(state.Open(cap))
	draft := Draft{Name: "Example", URL: "https://example.test"}
	s.True(state.Edit(1, 1, draft, cap))
	_, ok := state.BeginSubmit(1, 2, cap)
	s.True(ok)
	s.True(state.Complete(1, 2, nil, false))
	snapshot := state.Snapshot()
	s.False(snapshot.Active)
	s.Equal(uint64(1), snapshot.Completed)
}

func (s *StateSuite) TestGroupScopeRetentionAvailabilityAndDirtyRevert() {
	state := New()
	cap := groupCapabilities()
	s.Require().True(state.OpenEdit(shortcuts.Shortcut{
		ID: "existing", Revision: 7, GroupID: "custom-group", Name: "Example", URL: "https://example.test",
	}, cap))
	snapshot := state.Snapshot()
	s.Equal("custom-group", snapshot.GroupID)
	s.False(snapshot.Dirty)

	draft := Draft{Name: "Example", URL: "https://example.test", GroupID: "custom-group"}
	s.Require().True(state.Edit(snapshot.Instance, snapshot.Revision, draft, cap))
	snapshot = state.Snapshot()
	baselineRevision := snapshot.Revision

	renamed := cap
	renamed.Groups = []Choice{{ID: shortcuts.GeneralGroupID}, {ID: "custom-group", Label: "Renamed"}}
	state.SetCapabilities(renamed)
	snapshot = state.Snapshot()
	s.Equal(baselineRevision, snapshot.Revision)
	s.Equal("custom-group", snapshot.GroupID)
	s.Empty(snapshot.GroupHint)

	unavailable := renamed
	unavailable.GroupsReady = false
	unavailable.GroupsHint = "Groups could not be loaded."
	state.SetCapabilities(unavailable)
	snapshot = state.Snapshot()
	s.Equal(draft, state.draft())
	s.Equal("group", snapshot.FirstInvalid)
	s.Equal(unavailable.GroupsHint, snapshot.Errors["group"])
	_, ok := state.BeginSubmit(snapshot.Instance, snapshot.Revision, unavailable)
	s.False(ok)

	deleted := renamed
	deleted.Groups = []Choice{{ID: shortcuts.GeneralGroupID}}
	state.SetCapabilities(deleted)
	snapshot = state.Snapshot()
	s.Equal("custom-group", snapshot.GroupID)
	s.Equal("group", snapshot.FirstInvalid)
	valid := deleted
	valid.Groups = append(valid.Groups, Choice{ID: "other-group"})
	validDraft := draft
	validDraft.GroupID = "other-group"
	s.Require().True(state.Edit(snapshot.Instance, snapshot.Revision, validDraft, valid))
	s.True(state.Snapshot().Dirty)
	validDraft.GroupID = "custom-group"
	snapshot = state.Snapshot()
	s.Require().True(state.Edit(snapshot.Instance, snapshot.Revision, validDraft, cap))
	s.False(state.Snapshot().Dirty)
}

func (s *StateSuite) TestCapabilitiesPreserveFailedWriteAndDraft() {
	state := New()
	cap := groupCapabilities()
	s.Require().True(state.Open(cap))
	draft := Draft{Name: "Example", URL: "https://example.test", GroupID: shortcuts.GeneralGroupID}
	s.Require().True(state.Edit(1, 1, draft, cap))
	snapshot := state.Snapshot()
	_, ok := state.BeginSubmit(1, snapshot.Revision, cap)
	s.Require().True(ok)
	s.Require().True(state.Complete(1, snapshot.Revision, errors.New("write failed"), false))
	snapshot = state.Snapshot()
	revision := snapshot.Revision
	state.SetCapabilities(cap)
	snapshot = state.Snapshot()
	s.Equal(revision, snapshot.Revision)
	s.Equal(draft, state.draft())
	s.Equal("Could not save the shortcut.", snapshot.Errors["storage"])
}

func (s *StateSuite) TestEditRetainsCapturedIdentityAndConflictDraft() {
	state := New()
	item := shortcuts.Shortcut{
		ID: "opaque", Revision: 9, GroupID: "custom-group", Name: "Original", URL: "https://example.test",
		BrowserID: "missing.desktop", Private: true,
	}
	cap := groupCapabilities()
	cap.PrivateSupported = true
	s.Require().True(state.OpenEdit(item, cap))
	s.False(state.Snapshot().Dirty)
	draft := Draft{Name: "Renamed", URL: "https://example.test/changed", BrowserID: item.BrowserID, Private: true}
	s.Require().True(state.Edit(1, 1, draft, cap))
	target, ok := state.EditTarget()
	s.Require().True(ok)
	s.Equal(item, target)
	draftValue, ok := state.BeginSubmit(1, 2, cap)
	s.Require().True(ok)
	s.Equal("custom-group", draftValue.GroupID)
	s.True(state.Complete(1, 2, shortcuts.ErrConflict, false))
	current := state.Snapshot()
	s.True(current.Active)
	s.Equal(draft.Name, current.Name)
	s.Equal(item.BrowserID, current.BrowserID)
	s.True(current.Private)
	s.Contains(current.Errors["storage"], "changed or was deleted")
	s.True(state.Discard(1, 2))
	s.True(state.Open(groupCapabilities()))
	current = state.Snapshot()
	s.False(current.Editing)
	s.Empty(current.Name)
	s.Empty(current.BrowserID)
	s.False(current.Private)
	s.False(current.Dirty)
}

func (s *StateSuite) TestDeleteRequiresFreshIntentAfterFailureAndRejectsStaleCompletion() {
	state := New()
	item := shortcuts.Shortcut{ID: "captured", Revision: 4, GroupID: shortcuts.GeneralGroupID, Name: "Original"}
	s.Require().True(state.OpenDelete(item))
	s.True(state.CancelDelete(1))
	_, ok := state.BeginDelete(1)
	s.False(ok)
	s.Require().True(state.OpenDelete(item))
	target, ok := state.BeginDelete(2)
	s.Require().True(ok)
	s.Equal(item, target)
	s.False(state.Snapshot().Deletion.Active)
	s.True(state.Snapshot().Deletion.Busy)
	s.False(state.CancelDelete(2))
	s.False(state.OpenDelete(item))
	s.False(state.Open(groupCapabilities()))
	_, ok = state.BeginDelete(2)
	s.False(ok)
	s.False(state.CompleteDelete(1, nil))
	s.True(state.CompleteDelete(2, errors.New("write failed")))
	s.False(state.Snapshot().Deletion.Active)
	s.False(state.Snapshot().Deletion.Busy)
	s.Equal(uint64(0), state.Snapshot().Deletion.Completed)
	_, ok = state.BeginDelete(2)
	s.False(ok)
	replacement := shortcuts.Shortcut{ID: "replacement", Revision: 8, GroupID: shortcuts.GeneralGroupID, Name: "Other"}
	s.True(state.OpenDelete(replacement))
	s.False(state.CompleteDelete(2, nil))
	s.False(state.CancelDelete(2))
	target, ok = state.BeginDelete(3)
	s.Require().True(ok)
	s.Equal(replacement, target)
	s.True(state.CompleteDelete(3, shortcuts.ErrConflict))
	s.Require().True(state.OpenDelete(replacement))
	_, ok = state.BeginDelete(4)
	s.Require().True(ok)
	s.True(state.CompleteDelete(4, nil))
	s.False(state.CompleteDelete(4, nil))
	s.False(state.Snapshot().Deletion.Active)
	s.Equal(uint64(1), state.Snapshot().Deletion.Completed)
}
