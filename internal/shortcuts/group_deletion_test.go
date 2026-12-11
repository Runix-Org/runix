package shortcuts

import (
	"context"
	"database/sql"
	"errors"
)

func (s *StoreSuite) TestGroupDeletionRejectsChangedVisibilityAndRollsBackOwnedPreferences() {
	ctx := context.Background()
	owner := s.owner(s.env())
	store := s.open(owner)
	group, err := store.CreateGroup(ctx, NewGroup("Private collection"))
	s.Require().NoError(err)
	member, err := store.Create(ctx, Shortcut{GroupID: group.ID, Name: "Keep", URL: "https://example.test/"})
	s.Require().NoError(err)
	capture, err := store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	general := capture.General
	general.ShowInRoot = false
	_, err = store.UpdateGroup(ctx, general)
	s.Require().NoError(err)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, capture, nil), ErrConflict)
	capture, err = store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	group.IncludeInSearch = false
	_, err = store.UpdateGroup(ctx, group)
	s.Require().NoError(err)
	s.ErrorIs(store.DeleteGroupAndMove(ctx, capture, nil), ErrConflict)
	capture, err = store.CaptureGroup(ctx, group.ID)
	s.Require().NoError(err)
	command := GroupCommandID(group.ID)
	s.Require().NoError(owner.Write(ctx, func(tx *sql.Tx) error {
		for index, target := range []struct{ provider, item, alias string }{
			{"runix", command, "privateview"}, {"shortcut", member.ID, "member"}, {"desktop", "keep.desktop", "keep"},
		} {
			if _, writeErr := tx.ExecContext(ctx, "INSERT INTO favorite_preferences VALUES(?,?,?)",
				target.provider, target.item, index); writeErr != nil {
				return writeErr
			}
			if _, writeErr := tx.ExecContext(ctx, "INSERT INTO alias_preferences VALUES(?,?,?,?)",
				target.provider, target.item, target.alias, target.alias); writeErr != nil {
				return writeErr
			}
		}
		return nil
	}))
	before, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	rejected := errors.New("assignment data cannot be read")
	s.ErrorIs(store.DeleteGroupAndMove(ctx, capture, func(context.Context, *sql.Tx) error { return rejected }),
		ErrUnavailable)
	after, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	s.Equal(before, after)
	assertOwned := func(wantCommand int) {
		s.Require().NoError(owner.Read(ctx, func(tx *sql.Tx) error {
			for _, table := range []string{"favorite_preferences", "alias_preferences"} {
				var commandCount, retained int
				if readErr := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+
					" WHERE provider_id='runix' AND item_id=?", command).Scan(&commandCount); readErr != nil {
					return readErr
				}
				if readErr := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+
					" WHERE provider_id!='runix'").Scan(&retained); readErr != nil {
					return readErr
				}
				s.Equal(wantCommand, commandCount)
				s.Equal(2, retained)
			}
			return nil
		}))
	}
	assertOwned(1)
	s.Require().NoError(store.DeleteGroupAndMove(ctx, capture, nil))
	assertOwned(0)
	after, err = store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	s.Require().Len(after.Shortcuts, 1)
	member.GroupID, member.Revision = GeneralGroupID, member.Revision+1
	s.Equal(member, after.Shortcuts[0])
	// Empty groups need explicit membership approval too, and can be removed normally.
	empty, err := store.CreateGroup(ctx, NewGroup("Empty"))
	s.Require().NoError(err)
	approved, err := store.CaptureGroup(ctx, empty.ID)
	s.Require().NoError(err)
	s.Require().NoError(store.DeleteGroupAndMove(ctx, approved, nil))
}
