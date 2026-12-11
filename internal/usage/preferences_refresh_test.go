package usage

import (
	"context"
	"database/sql"
	"time"

	"runix/internal/launchable"
)

func (s *PreferencesSuite) TestExternalPurgeRefreshReleasesOnlyDeletedMetadata() {
	ctx := context.Background()
	store := openTestPreferences(s.T(), Environment{StateHome: s.T().TempDir()})
	deleted := launchable.Identity{ProviderID: "note", ItemID: "deleted"}
	survivor := launchable.Identity{ProviderID: "note", ItemID: "survivor"}
	_, err := store.SetFavorite(ctx, deleted, true)
	s.Require().NoError(err)
	_, err = store.SetFavorite(ctx, survivor, true)
	s.Require().NoError(err)
	_, err = store.SetAlias(ctx, deleted, "released")
	s.Require().NoError(err)
	_, err = store.SetAlias(ctx, survivor, "retained")
	s.Require().NoError(err)
	session := NewSession(Environment{StateHome: s.T().TempDir()},
		func(context.Context) (PreferenceStorage, error) { return store, nil }, nil)
	defer session.Close()
	s.Require().Eventually(func() bool {
		return session.Favorites().Known() && session.Aliases().Known()
	}, time.Second, time.Millisecond)
	s.True(session.Favorites().Contains(deleted))
	s.Require().NoError(store.data.Write(ctx, func(tx *sql.Tx) error {
		for _, query := range []string{
			"DELETE FROM favorite_preferences WHERE provider_id=? AND item_id=?",
			"DELETE FROM alias_preferences WHERE provider_id=? AND item_id=?",
		} {
			if _, deleteErr := tx.ExecContext(ctx, query,
				deleted.ProviderID, deleted.ItemID); deleteErr != nil {
				return deleteErr
			}
		}
		return nil
	}))
	session.RefreshPreferences()
	s.Require().Eventually(func() bool {
		_, reserved := session.Aliases().Get(deleted)
		return !session.Favorites().Contains(deleted) && !reserved
	}, time.Second, time.Millisecond)
	s.True(session.Favorites().Contains(survivor))
	alias, ok := session.Aliases().Get(survivor)
	s.Require().True(ok)
	s.Equal("retained", alias.Text)
	_, reserved := session.Aliases().LookupKey("released")
	s.False(reserved)
}

func (s *PreferencesSuite) TestGroupCommandWritesRequireExistingTargetOnlyForOwnedProvider() {
	ctx := context.Background()
	store := openTestPreferences(s.T(), Environment{StateHome: s.T().TempDir()})
	missingGroup := launchable.Identity{ProviderID: "runix", ItemID: "shortcuts-group:missing"}
	_, err := store.SetFavorite(ctx, missingGroup, true)
	s.Error(err)
	_, err = store.SetAlias(ctx, missingGroup, "group alias")
	s.Error(err)

	unavailable := launchable.Identity{ProviderID: "note", ItemID: "missing"}
	_, err = store.SetFavorite(ctx, unavailable, true)
	s.NoError(err, "unrelated missing provider identities remain retained")
	_, err = store.SetAlias(ctx, unavailable, "retained alias")
	s.NoError(err)
	order, err := store.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{unavailable}, order)
	aliases, err := store.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Contains(aliases, unavailable)
}
