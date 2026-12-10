package shortcutgroupform

import (
	"errors"
	"testing"

	"runix/internal/shortcuts"

	"github.com/stretchr/testify/suite"
)

type StateSuite struct{ suite.Suite }

func TestStateSuite(t *testing.T) { suite.Run(t, new(StateSuite)) }

func (s *StateSuite) TestNormalizedDirtyRevertAndAtomicCapturedEdit() {
	state := New()
	group := shortcuts.Group{ID: "work", Revision: 7, Name: "Work", Icon: "folder", IncludeInSearch: true}
	s.Require().True(state.OpenEdit(group))
	opening := state.Snapshot()
	s.False(opening.CanSubmit)
	draft := opening.Draft
	draft.Name, draft.Icon, draft.ShowInRoot, draft.IncludeInSearch = " Personal ", "globe", true, false
	s.Require().True(state.Edit(opening.Instance, opening.Revision, draft))
	changed := state.Snapshot()
	s.True(changed.Dirty)
	s.True(changed.CanSubmit)
	reverted := opening.Draft
	reverted.Name = " Work "
	s.Require().True(state.Edit(changed.Instance, changed.Revision, reverted))
	current := state.Snapshot()
	s.False(current.Dirty)
	s.False(current.CanSubmit)
	s.Equal(" Work ", current.Name)
	s.Require().True(state.Edit(current.Instance, current.Revision, draft))
	current = state.Snapshot()
	captured, ok := state.BeginSubmit(current.Instance, current.Revision)
	s.Require().True(ok)
	s.Equal(group.ID, captured.ID)
	s.Equal(group.Revision, captured.Revision)
	s.Equal(draft.Name, captured.Name)
	s.Equal(draft.Icon, captured.Icon)
	s.True(captured.ShowInRoot)
	s.False(captured.IncludeInSearch)
	s.False(state.Discard(current.Instance, current.Revision))
	s.False(state.Edit(current.Instance, current.Revision, opening.Draft))
	_, ok = state.BeginSubmit(current.Instance, current.Revision)
	s.False(ok)
	s.Require().True(state.Complete(current.Instance, current.Revision, nil))
	s.False(state.Snapshot().Active)
	s.False(state.Snapshot().Dirty)
	s.Equal(uint64(1), state.Snapshot().Completed)
}

func (s *StateSuite) TestCreateValidationAndSubmissionFocus() {
	state := New()
	s.Require().True(state.Open())
	opening := state.Snapshot()
	s.Empty(opening.Errors)
	s.Equal("folder", opening.Icon)
	s.False(opening.ShowInRoot)
	s.True(opening.IncludeInSearch)
	_, ok := state.BeginSubmit(opening.Instance, opening.Revision)
	s.False(ok)
	s.Equal("name", state.Snapshot().FirstInvalid)
	sequence := state.Snapshot().SubmitSequence
	_, ok = state.BeginSubmit(opening.Instance, opening.Revision)
	s.False(ok)
	s.Greater(state.Snapshot().SubmitSequence, sequence)
	for _, name := range []string{"  ", "two\nlines", "two\u2028lines", string([]byte{0xff})} {
		s.Run(name, func() {
			current := state.Snapshot()
			draft := current.Draft
			draft.Name = name
			s.Require().True(state.Edit(current.Instance, current.Revision, draft))
			s.Contains(state.Snapshot().Errors, "name")
			s.False(state.Snapshot().CanSubmit)
		})
	}
	current := state.Snapshot()
	draft := current.Draft
	draft.Name, draft.Icon = "Work", "/tmp/icon.svg"
	s.Require().True(state.Edit(current.Instance, current.Revision, draft))
	s.Contains(state.Snapshot().Errors, "icon")
	current = state.Snapshot()
	draft.Icon = "link"
	s.Require().True(state.Edit(current.Instance, current.Revision, draft))
	current = state.Snapshot()
	captured, ok := state.BeginSubmit(current.Instance, current.Revision)
	s.Require().True(ok)
	s.Empty(captured.ID)
	s.Zero(captured.Revision)
	s.False(captured.System)
	s.Equal("Work", captured.Name)
	s.Equal("link", captured.Icon)
}

func (s *StateSuite) TestGeneralNameImmutableWhileIconAndVisibilityEditable() {
	state := New()
	general := shortcuts.Group{
		ID: shortcuts.GeneralGroupID, Revision: 3, Name: "General", System: true,
		Icon: "folder", ShowInRoot: true, IncludeInSearch: true,
	}
	s.Require().True(state.OpenEdit(general))
	opening := state.Snapshot()
	s.True(opening.System)
	draft := opening.Draft
	draft.Name = "Other"
	s.False(state.Edit(opening.Instance, opening.Revision, draft))
	s.Equal("General", state.Snapshot().Name)
	draft.Name, draft.Icon, draft.ShowInRoot, draft.IncludeInSearch = "General", "inbox", false, false
	s.Require().True(state.Edit(opening.Instance, opening.Revision, draft))
	current := state.Snapshot()
	captured, ok := state.BeginSubmit(current.Instance, current.Revision)
	s.Require().True(ok)
	s.Equal(general.ID, captured.ID)
	s.Equal(general.Revision, captured.Revision)
	s.True(captured.System)
	s.Equal("General", captured.Name)
	s.Equal("inbox", captured.Icon)
	s.False(captured.ShowInRoot)
	s.False(captured.IncludeInSearch)
}

func (s *StateSuite) TestFailedWritesKeepDraftAndCapturedRevisionForExplicitRetry() {
	for _, failure := range []error{shortcuts.ErrDuplicateName, shortcuts.ErrConflict, errors.New("disk full")} {
		s.Run(failure.Error(), func() {
			state := New()
			group := shortcuts.Group{ID: "group", Revision: 9, Name: "Old", Icon: "folder"}
			s.Require().True(state.OpenEdit(group))
			opening := state.Snapshot()
			draft := opening.Draft
			draft.Name, draft.Icon = " New ", "globe"
			s.Require().True(state.Edit(opening.Instance, opening.Revision, draft))
			current := state.Snapshot()
			_, ok := state.BeginSubmit(current.Instance, current.Revision)
			s.Require().True(ok)
			s.False(state.Complete(current.Instance, current.Revision+1, nil))
			s.Require().True(state.Complete(current.Instance, current.Revision, failure))
			failed := state.Snapshot()
			s.True(failed.Active)
			s.False(failed.Busy)
			s.Equal(draft, failed.Draft)
			s.Zero(failed.Completed)
			if errors.Is(failure, shortcuts.ErrDuplicateName) {
				s.Equal("name", failed.FirstInvalid)
				s.Contains(failed.Errors, "name")
			} else {
				s.Contains(failed.Errors, "storage")
			}
			if errors.Is(failure, shortcuts.ErrConflict) {
				s.Contains(failed.Errors["storage"], "open the group again")
			}
			captured, ok := state.BeginSubmit(failed.Instance, failed.Revision)
			s.Require().True(ok)
			s.Equal(group.ID, captured.ID)
			s.Equal(group.Revision, captured.Revision)
			s.Equal(draft.Name, captured.Name)
		})
	}
}

func (s *StateSuite) TestDiscardAndReplacementRejectObsoleteCommands() {
	state := New()
	s.Require().True(state.Open())
	old := state.Snapshot()
	s.Require().True(state.Edit(old.Instance, old.Revision, Draft{
		Name: "Discarded", Icon: "folder", IncludeInSearch: true,
	}))
	old = state.Snapshot()
	s.Require().True(state.Discard(old.Instance, old.Revision))
	s.False(state.Snapshot().Dirty)
	s.Require().True(state.Open())
	current := state.Snapshot()
	s.NotEqual(old.Instance, current.Instance)
	s.False(state.Discard(old.Instance, old.Revision))
	s.False(state.Edit(old.Instance, old.Revision, Draft{Name: "Old", Icon: "globe"}))
	s.False(state.Complete(old.Instance, old.Revision, nil))
	s.Equal(current, state.Snapshot())
}
