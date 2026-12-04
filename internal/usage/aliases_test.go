package usage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"

	"runix/internal/datadb"
	"runix/internal/launchable"
)

func (s *StoreSuite) TestAliasesPersistNormalizeAndReturnOwnedSnapshots() {
	ctx := context.Background()
	env := s.env()
	store := s.openPreferences(env)
	first := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	second := launchable.Identity{ProviderID: "shortcut", ItemID: "two"}
	got, err := store.SetAlias(ctx, first, "Straße")
	s.Require().NoError(err)
	s.Equal(Alias{Text: "straße", Key: "strasse"}, got[first])
	got[second] = Alias{Text: "corruption", Key: "corruption"}
	_, err = store.SetAlias(ctx, second, "Other")
	s.Require().NoError(err)
	unchanged, err := store.SetAlias(ctx, first, "straße")
	s.Require().NoError(err)
	s.Equal(Alias{Text: "straße", Key: "strasse"}, unchanged[first])
	spelling, err := store.SetAlias(ctx, first, "STRASSE")
	s.Require().NoError(err)
	s.Equal("strasse", spelling[first].Key)
	s.Equal("strasse", spelling[first].Text)
	store = s.openPreferences(env)
	loaded, err := store.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Equal(map[launchable.Identity]Alias{
		first:  {Text: "strasse", Key: "strasse"},
		second: {Text: "other", Key: "other"},
	}, loaded)
}

func (s *StoreSuite) TestAliasConflictPreservesBothOwnersAndStaleUpdates() {
	ctx := context.Background()
	env := s.env()
	firstStore := s.openPreferences(env)
	secondStore := s.openPreferences(env)
	first := launchable.Identity{ProviderID: "desktop", ItemID: "first"}
	second := launchable.Identity{ProviderID: "desktop", ItemID: "second"}
	_, err := firstStore.SetAlias(ctx, first, "Reserved")
	s.Require().NoError(err)
	_, err = firstStore.SetAlias(ctx, second, "Other")
	s.Require().NoError(err)
	_, err = secondStore.SetAlias(ctx, first, "Reserved")
	s.Require().NoError(err)
	_, err = secondStore.SetAlias(ctx, first, "Other")
	var conflict *AliasConflictError
	s.Require().True(errors.As(err, &conflict))
	s.Equal(second, conflict.Identity)
	s.Equal(Alias{Text: "other", Key: "other"}, conflict.Alias)
	loaded, loadErr := firstStore.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "reserved", Key: "reserved"}, loaded[first])
	s.Equal(Alias{Text: "other", Key: "other"}, loaded[second])
	updated, updateErr := secondStore.SetAlias(ctx, second, "Changed")
	s.Require().NoError(updateErr)
	s.Equal(Alias{Text: "reserved", Key: "reserved"}, updated[first])
}

func (s *StoreSuite) TestIndependentStoresRaceForCanonicalAlias() {
	ctx := context.Background()
	env := s.env()
	stores := []*PreferenceStore{s.openPreferences(env), s.openPreferences(env)}
	ids := []launchable.Identity{
		{ProviderID: "desktop", ItemID: "one"},
		{ProviderID: "desktop", ItemID: "two"},
	}
	start := make(chan struct{})
	var group sync.WaitGroup
	results := make([]error, 2)
	for i := range stores {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			<-start
			_, results[i] = stores[i].SetAlias(ctx, ids[i], []string{"Straße", "STRASSE"}[i])
		}(i)
	}
	close(start)
	group.Wait()
	successes := 0
	conflicts := 0
	for _, err := range results {
		if err == nil {
			successes++
		} else {
			var conflict *AliasConflictError
			if errors.As(err, &conflict) {
				conflicts++
			}
		}
	}
	s.Equal(1, successes)
	s.Equal(1, conflicts)
	aliases, err := stores[0].LoadAliases(ctx)
	s.Require().NoError(err)
	s.Len(aliases, 1)
}

func (s *StoreSuite) TestAliasMutationAndRemovalRollbackOnConstraintFailure() {
	ctx := context.Background()
	env := s.env()
	store := s.openPreferences(env)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	_, err := store.SetAlias(ctx, id, "Original")
	s.Require().NoError(err)
	s.Require().NoError(store.data.Write(ctx, func(tx *sql.Tx) error {
		_, triggerErr := tx.ExecContext(ctx, `CREATE TRIGGER reject_alias_update BEFORE UPDATE ON alias_preferences
			BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
		return triggerErr
	}))
	_, err = store.SetAlias(ctx, id, "Replacement")
	s.Require().Error(err)
	loaded, loadErr := store.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "original", Key: "original"}, loaded[id])
	s.Require().NoError(store.data.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DROP TRIGGER reject_alias_update"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `CREATE TRIGGER reject_alias_delete BEFORE DELETE ON alias_preferences
			BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
		return err
	}))
	removed, removeErr := store.RemoveAlias(ctx, id)
	s.Require().Error(removeErr)
	s.Nil(removed)
	loaded, loadErr = store.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "original", Key: "original"}, loaded[id])
}

func (s *StoreSuite) TestAliasRemovalReleasesCanonicalKey() {
	ctx := context.Background()
	store := s.openPreferences(s.env())
	first := launchable.Identity{ProviderID: "desktop", ItemID: "first"}
	second := launchable.Identity{ProviderID: "desktop", ItemID: "second"}
	_, err := store.SetAlias(ctx, first, "Reserved")
	s.Require().NoError(err)
	removed, err := store.RemoveAlias(ctx, first)
	s.Require().NoError(err)
	s.Empty(removed)
	owned, err := store.SetAlias(ctx, second, "RESERVED")
	s.Require().NoError(err)
	s.Equal(Alias{Text: "reserved", Key: "reserved"}, owned[second])
}

func (s *StoreSuite) TestInvalidAliasDataRemainsUnchanged() {
	for _, kind := range []string{"table", "data", "version"} {
		s.Run(kind, func() {
			ctx := s.T().Context()
			env := s.env()
			dataEnv := datadb.Environment{DataHome: env.StateHome + ".data"}
			data, err := datadb.Open(context.Background(), dataEnv)
			s.Require().NoError(err)
			s.Require().NoError(data.Close(context.Background()))
			path, pathErr := dataEnv.Path()
			s.Require().NoError(pathErr)
			db, openErr := sql.Open("sqlite", path)
			s.Require().NoError(openErr)
			switch kind {
			case "table":
				_, err = db.ExecContext(ctx,
					"DROP TABLE alias_preferences; CREATE TABLE alias_preferences(item TEXT) STRICT")
			case "data":
				_, err = db.ExecContext(ctx, `INSERT INTO alias_preferences VALUES('desktop','item','invalid','wrong')`)
			case "version":
				_, err = db.ExecContext(ctx, "PRAGMA user_version=999")
			}
			s.Require().NoError(err)
			s.Require().NoError(db.Close())
			before, readErr := os.ReadFile(path)
			s.Require().NoError(readErr)
			owner, openErr := datadb.Open(context.Background(), dataEnv)
			if openErr == nil {
				_, openErr = OpenPreferences(context.Background(), owner, env)
				s.Require().NoError(owner.Close(context.Background()))
			}
			s.Error(openErr)
			after, readErr := os.ReadFile(path)
			s.Require().NoError(readErr)
			s.Equal(before, after)
		})
	}
}
