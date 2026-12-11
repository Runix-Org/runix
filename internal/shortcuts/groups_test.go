package shortcuts

import (
	"context"
	"database/sql"
	"sync"

	"runix/data/icons"
	"runix/internal/datadb"
	"runix/internal/launchable"
)

func (s *StoreSuite) TestGroupDefaultsValidationAndUnicodeUniqueness() {
	ctx := context.Background()
	store := s.open(s.owner(s.env()))
	snapshot, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	s.Require().Len(snapshot.Groups, 1)
	general := snapshot.Groups[0]
	s.Equal(GeneralGroupID, general.ID)
	s.True(general.System)
	s.True(general.ShowInRoot)
	s.True(general.IncludeInSearch)
	for _, icon := range GroupIcons() {
		s.Contains(icons.Assets(), icon)
	}
	group, err := store.CreateGroup(ctx, NewGroup(" Straße "))
	s.Require().NoError(err)
	s.Equal("Straße", group.Name)
	s.False(group.System)
	s.False(group.ShowInRoot)
	s.True(group.IncludeInSearch)
	for _, name := range []string{"STRASSE", "general", "GENERAL"} {
		_, err = store.CreateGroup(ctx, NewGroup(name))
		s.ErrorIs(err, ErrDuplicateName)
	}
	_, err = store.CreateGroup(ctx, NewGroup("e\u0301"))
	s.Require().NoError(err)
	_, err = store.CreateGroup(ctx, NewGroup("É"))
	s.ErrorIs(err, ErrDuplicateName)
	for _, name := range []string{"", "  ", "two\nlines", "two\u2028lines"} {
		_, err = store.CreateGroup(ctx, NewGroup(name))
		s.ErrorIs(err, ErrValidation)
	}
	group.Icon = "/tmp/custom.svg"
	_, err = store.UpdateGroup(ctx, group)
	s.ErrorIs(err, ErrValidation)
	general.Name = "Renamed"
	_, err = store.UpdateGroup(ctx, general)
	s.ErrorIs(err, ErrValidation)
	general.Name, general.Icon, general.ShowInRoot = "General", "globe", false
	updated, err := store.UpdateGroup(ctx, general)
	s.Require().NoError(err)
	s.Equal(general.ID, updated.ID)
	s.Equal(general.Revision+1, updated.Revision)
	capture, err := store.CaptureGroup(ctx, GeneralGroupID)
	s.Require().NoError(err)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, capture, nil), ErrValidation)
}

func (s *StoreSuite) TestRequiredMembershipMovesAndStaleDeletion() {
	ctx := context.Background()
	store := s.open(s.owner(s.env()))
	group, err := store.CreateGroup(ctx, NewGroup("Work"))
	s.Require().NoError(err)
	for _, id := range []string{"", "missing", " general"} {
		_, err = store.Create(ctx, Shortcut{GroupID: id, Name: "Invalid", URL: "https://example.test/"})
		s.ErrorIs(err, ErrValidation)
	}
	first, err := store.Create(ctx, Shortcut{
		GroupID: group.ID, Name: "Saved", URL: "https://example.test/?x=1#fragment",
		Description: "Keep", BrowserID: "browser.desktop", Private: true,
	})
	s.Require().NoError(err)
	_, err = store.Create(ctx, Shortcut{GroupID: GeneralGroupID, Name: first.Name, URL: first.URL})
	s.ErrorIs(err, ErrDuplicateName, "shortcut names remain globally unique")
	capture, err := store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	second, err := store.Create(ctx, Shortcut{GroupID: group.ID, Name: "Second", URL: first.URL})
	s.Require().NoError(err)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, capture, nil), ErrConflict)
	fresh, err := store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	second.GroupID = GeneralGroupID
	second, err = store.Update(ctx, second)
	s.Require().NoError(err)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, fresh, nil), ErrConflict)
	fresh, err = store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	s.Require().NoError(store.DeleteGroupAndMove(ctx, fresh, nil))
	_, err = store.Update(ctx, first)
	s.ErrorIs(err, ErrConflict, "a moved shortcut rejects its stale captured edit")
	first.GroupID = GeneralGroupID
	_, err = store.Update(ctx, first)
	s.ErrorIs(err, ErrConflict, "the move invalidates old shortcut revisions")
	snapshot, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	s.Len(snapshot.Groups, 1)
	s.Require().Len(snapshot.Shortcuts, 2)
	moved := snapshot.Shortcuts[0]
	s.Equal(first.ID, moved.ID)
	s.Equal(first.Revision+1, moved.Revision)
	first.Revision, first.GroupID = moved.Revision, GeneralGroupID
	s.Equal(first, moved, "all non-membership content survives the move")
	s.Equal(second, snapshot.Shortcuts[1])
	_, err = store.Create(ctx, Shortcut{GroupID: group.ID, Name: "Gone", URL: first.URL})
	s.ErrorIs(err, ErrValidation)
}

func (s *StoreSuite) TestGroupConcurrentUpdatesRollbackAndCancellation() {
	ctx := context.Background()
	env := s.env()
	owner := s.owner(env)
	store := s.open(owner)
	other := s.open(s.owner(env))
	group, err := store.CreateGroup(ctx, NewGroup("Shared"))
	s.Require().NoError(err)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for index, name := range []string{"One", "Two"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			changed := group
			changed.Name = name
			target := store
			if index == 1 {
				target = other
			}
			_, updateErr := target.UpdateGroup(ctx, changed)
			results <- updateErr
		}()
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for result := range results {
		if result == nil {
			success++
		} else {
			s.ErrorIs(result, ErrConflict)
			conflicts++
		}
	}
	s.Equal(1, success)
	s.Equal(1, conflicts)
	_, err = other.CreateGroup(ctx, NewGroup("e\u0301"))
	s.Require().NoError(err)
	_, err = store.CreateGroup(ctx, NewGroup("É"))
	s.ErrorIs(err, ErrDuplicateName)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, GroupCapture{Group: group, Members: []GroupMember{}}, nil), ErrConflict)
	capture, err := store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	item, err := store.Create(ctx, Shortcut{GroupID: group.ID, Name: "Keep", URL: "https://keep.test/"})
	s.Require().NoError(err)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, capture, nil), ErrConflict)
	capture, err = store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	s.Require().NoError(owner.Write(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(ctx, `CREATE TRIGGER reject_group_delete BEFORE DELETE ON shortcut_groups
   BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
		return writeErr
	}))
	before, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, capture, nil), ErrUnavailable)
	after, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	s.Equal(before, after, "failed delete rolls back member moves and revisions")
	s.Contains(after.Shortcuts, item)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = store.CreateGroup(cancelled, NewGroup("Cancelled"))
	s.ErrorIs(err, context.Canceled)
	s.Require().NoError(owner.Close(ctx))
	_, err = store.CreateGroup(ctx, NewGroup("Closed"))
	s.ErrorIs(err, ErrClosed)
}

func (s *ProviderSuite) TestGroupCommitsPublishCoherentMembershipAndRetireOnlyGroupCommand() {
	ctx := context.Background()
	p, updates := s.start(datadb.Environment{DataHome: s.T().TempDir()})
	s.initial(updates)
	var deleted []launchable.Identity
	p.deleted = func(id launchable.Identity) { deleted = append(deleted, id) }
	group, err := p.CreateGroup(ctx, NewGroup("Work"))
	s.Require().NoError(err)
	s.initial(updates)
	item, err := p.Create(ctx, Shortcut{GroupID: group.ID, Name: "Keep", URL: "https://keep.test/"})
	s.Require().NoError(err)
	before := s.initial(updates)
	capture, err := p.CaptureGroup(group.ID)
	s.Require().NoError(err)
	owned, err := p.CaptureSnapshot()
	s.Require().NoError(err)
	owned.Groups[0].Name = "Do not publish"
	s.Require().NoError(p.DeleteGroupAndMove(ctx, capture, nil))
	after := s.initial(updates)
	s.Equal([]launchable.Identity{{ProviderID: "runix", ItemID: GroupCommandID(group.ID)}}, deleted)
	s.Equal(before.Generation()+1, after.Generation())
	moved, err := p.Capture(item.ID, after.Generation())
	s.Require().NoError(err)
	s.Equal(GeneralGroupID, moved.GroupID)
	s.Equal(item.Revision+1, moved.Revision)
	state, err := p.CaptureSnapshot()
	s.Require().NoError(err)
	s.Require().Len(state.Groups, 1)
	s.Equal("General", state.Groups[0].Name)
	s.Equal([]Shortcut{moved}, state.Shortcuts)
	s.ErrorIs(p.DeleteGroupAndMove(ctx, capture, nil), ErrConflict)
	select {
	case <-updates:
		s.Fail("failed group deletion published a snapshot")
	default:
	}
	p.Close()
	_, err = p.CreateGroup(ctx, NewGroup("Closed"))
	s.ErrorIs(err, ErrClosed)
}
