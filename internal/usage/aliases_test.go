package usage

import (
	"context"
	"errors"
	"os"
	"sync"

	"runix/internal/launchable"
)

func (s *StoreSuite) TestAliasesPersistNormalizeAndReturnOwnedSnapshots() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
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
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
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
	firstStore := s.open(env)
	secondStore := s.open(env)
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
	stores := []*Store{s.open(env), s.open(env)}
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
	store := s.open(env)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	_, err := store.SetAlias(ctx, id, "Original")
	s.Require().NoError(err)
	db := s.raw(env)
	s.exec(db, `CREATE TRIGGER reject_alias_update BEFORE UPDATE ON alias_preferences
		BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
	_, err = store.SetAlias(ctx, id, "Replacement")
	s.Require().Error(err)
	loaded, loadErr := store.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "original", Key: "original"}, loaded[id])
	s.exec(db, `DROP TRIGGER reject_alias_update`)
	s.exec(db, `CREATE TRIGGER reject_alias_delete BEFORE DELETE ON alias_preferences
		BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
	removed, removeErr := store.RemoveAlias(ctx, id)
	s.Require().Error(removeErr)
	s.Nil(removed)
	loaded, loadErr = store.LoadAliases(ctx)
	s.Require().NoError(loadErr)
	s.Equal(Alias{Text: "original", Key: "original"}, loaded[id])
}

func (s *StoreSuite) TestAliasRemovalReleasesCanonicalKey() {
	ctx := context.Background()
	store := s.open(s.env())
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

func (s *StoreSuite) TestInvalidAliasDatabasesRemainUnchanged() {
	for _, kind := range []string{"table", "data", "version"} {
		s.Run(kind, func() {
			env := s.env()
			store := s.open(env)
			s.Require().NoError(store.Close(context.Background()))
			db := s.raw(env)
			switch kind {
			case "table":
				s.exec(db, "DROP TABLE alias_preferences; CREATE TABLE alias_preferences(item TEXT) STRICT")
			case "data":
				s.exec(db, `INSERT INTO alias_preferences VALUES('desktop','item','invalid','wrong')`)
			case "version":
				s.exec(db, "PRAGMA user_version=12")
			}
			s.Require().NoError(db.Close())
			path, pathErr := env.Path()
			s.Require().NoError(pathErr)
			before, readErr := os.ReadFile(path)
			s.Require().NoError(readErr)
			bad, openErr := Open(context.Background(), env)
			s.Error(openErr)
			s.Nil(bad)
			after, readErr := os.ReadFile(path)
			s.Require().NoError(readErr)
			s.Equal(before, after)
		})
	}
}
