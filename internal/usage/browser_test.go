package usage

import (
	"context"
	"os"

	"runix/internal/launchable"
)

func (s *StoreSuite) TestV2UpgradeAndBrowserReopenPreserveState() {
	ctx := context.Background()
	env := s.env()
	db := s.raw(env)
	s.exec(db, createUsage+`; INSERT INTO launch_usage VALUES ('desktop','kept',17);`+createWindowGeometry+`;
		INSERT INTO window_geometry VALUES(1,-20,30,900,600,1); PRAGMA user_version=2`)
	s.Require().NoError(db.Close())
	store := s.open(env)
	id, err := store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Empty(id)
	s.Require().NoError(store.SaveDefaultBrowser(ctx, "missing-browser.desktop"))
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	id, err = store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("missing-browser.desktop", id)
	counts, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(Statistics{Count: 17}, counts[launchable.Identity{ProviderID: "desktop", ItemID: "kept"}])
	geometry, err := store.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: -20, Y: 30, Width: 900, Height: 600, Positioned: true}, geometry)
	s.Require().NoError(store.SaveDefaultBrowser(ctx, ""))
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	id, err = store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Empty(id)
	counts, err = store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(Statistics{Count: 17}, counts[launchable.Identity{ProviderID: "desktop", ItemID: "kept"}])
	geometry, err = store.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: -20, Y: 30, Width: 900, Height: 600, Positioned: true}, geometry)
}

func (s *StoreSuite) TestBrowserFailedWritesKeepCommittedPreference() {
	ctx := context.Background()
	store := s.open(s.env())
	s.Require().NoError(store.SaveDefaultBrowser(ctx, "original.desktop"))
	for _, id := range []string{" ", " leading.desktop", "bad\n.desktop", "bad\u2028.desktop", "\xff"} {
		s.Error(store.SaveDefaultBrowser(ctx, id))
	}
	s.exec(store.db, "PRAGMA query_only=ON")
	s.Error(store.SaveDefaultBrowser(ctx, "replacement.desktop"))
	s.Error(store.SaveDefaultBrowser(ctx, ""))
	s.exec(store.db, "PRAGMA query_only=OFF")
	id, err := store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("original.desktop", id)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.ErrorIs(store.SaveDefaultBrowser(canceled, "canceled.desktop"), context.Canceled)
	s.Require().NoError(store.Close(ctx))
	s.ErrorIs(store.SaveDefaultBrowser(ctx, "closed.desktop"), ErrClosed)
	_, err = store.LoadDefaultBrowser(ctx)
	s.ErrorIs(err, ErrClosed)
}

func (s *StoreSuite) TestBrowserSchemaFailuresPreserveDatabase() {
	for _, kind := range []string{"migration collision", "bad version three table", "invalid saved ID"} {
		s.Run(kind, func() {
			env := s.env()
			db := s.raw(env)
			s.exec(db, createUsage+`; INSERT INTO launch_usage VALUES ('desktop','kept',11);`+createWindowGeometry)
			switch kind {
			case "migration collision":
				s.exec(db, "CREATE TABLE browser_preference(value TEXT); PRAGMA user_version=2")
			case "bad version three table":
				s.exec(db, "CREATE TABLE browser_preference(id INTEGER PRIMARY KEY, desktop_id TEXT);"+
					" PRAGMA user_version=3")
			case "invalid saved ID":
				s.exec(db, createBrowserPreference+"; PRAGMA user_version=3")
				s.exec(db, "INSERT INTO browser_preference VALUES(1,?)", "bad\n.desktop")
			}
			s.Require().NoError(db.Close())
			path, err := env.Path()
			s.Require().NoError(err)
			before, err := os.ReadFile(path)
			s.Require().NoError(err)
			store, err := Open(context.Background(), env)
			s.Error(err)
			s.Nil(store)
			after, err := os.ReadFile(path)
			s.Require().NoError(err)
			s.Equal(before, after)
		})
	}
}
