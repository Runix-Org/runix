package usage

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/frecency"
	"runix/internal/launchable"
	"runix/internal/querykey"
)

type RankingResetSuite struct{ suite.Suite }

func TestRankingResetSuite(t *testing.T) { suite.Run(t, new(RankingResetSuite)) }

func (s *RankingResetSuite) openStore() (*Store, Environment) {
	env := Environment{StateHome: s.T().TempDir()}
	store, err := Open(context.Background(), env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(store.Close(context.Background())) })
	return store, env
}

func (s *RankingResetSuite) TestItemResetMissingRowPersistsZeroAndPreservesOtherState() {
	store, env := s.openStore()
	preferences := openTestPreferences(s.T(), env)
	ctx := context.Background()
	id := launchable.Identity{ProviderID: "desktop", ItemID: "missing"}
	other := launchable.Identity{ProviderID: "links", ItemID: "other"}
	key, ok := querykey.Prepare("private query")
	s.Require().True(ok)
	err := store.Increment(ctx, SuccessEvent{Identity: other, UnixMS: 100})
	s.Require().NoError(err)
	_, err = preferences.SetFavorite(ctx, id, true)
	s.Require().NoError(err)
	_, err = preferences.SetAlias(ctx, id, "saved alias")
	s.Require().NoError(err)
	_, err = store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: id, TimeMS: 200})
	s.Require().NoError(err)

	result, err := store.ResetRanking(ctx, id, 300)
	s.Require().NoError(err)
	reset, found := result.Statistics[id]
	s.Require().True(found)
	s.Equal(Statistics{Count: 0, Frecency: frecency.Value{}}, reset)
	s.Equal(int64(1), result.Statistics[other].Count)
	s.Equal(0, result.Preferences.Len())

	s.Require().NoError(store.Close(ctx))
	reopened, err := Open(ctx, env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(reopened.Close(context.Background())) })
	loaded, err := reopened.Load(ctx)
	s.Require().NoError(err)
	s.Equal(reset, loaded[id])
	err = reopened.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 400, SkipRanking: true})
	s.Require().NoError(err)
	loaded, err = reopened.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), loaded[id].Count)
	s.Equal(frecency.Value{}, loaded[id].Frecency)
	preferences = openTestPreferences(s.T(), env)
	favorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Contains(favorites, id)
	aliases, err := preferences.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Equal("saved alias", aliases[id].Text)
}

func (s *RankingResetSuite) TestGlobalResetIncludesUnavailableIdentities() {
	store, _ := s.openStore()
	ctx := context.Background()
	available := launchable.Identity{ProviderID: "desktop", ItemID: "available"}
	unavailable := launchable.Identity{ProviderID: "removed-provider", ItemID: "removed-item"}
	for i, id := range []launchable.Identity{available, unavailable} {
		err := store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: int64(100 + i)})
		s.Require().NoError(err)
	}
	key, ok := querykey.Prepare("another private query")
	s.Require().True(ok)
	_, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: unavailable, TimeMS: 300})
	s.Require().NoError(err)
	result, err := store.ResetRanking(ctx, launchable.Identity{}, 500)
	s.Require().NoError(err)
	s.Equal(2, len(result.Statistics))
	for _, id := range []launchable.Identity{available, unavailable} {
		stats := result.Statistics[id]
		s.Equal(int64(1), stats.Count)
		s.True(stats.LastSuccess.Valid)
		s.Equal(frecency.Value{}, stats.Frecency)
	}
	s.Equal(0, result.Preferences.Len())
}

func (s *RankingResetSuite) TestFailedResetRollsBackRankingAndPreferences() {
	store, _ := s.openStore()
	ctx := context.Background()
	id := launchable.Identity{ProviderID: "desktop", ItemID: "kept"}
	err := store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 100})
	s.Require().NoError(err)
	key, ok := querykey.Prepare("atomic query")
	s.Require().True(ok)
	_, err = store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: id, TimeMS: 200})
	s.Require().NoError(err)
	before, err := store.Load(ctx)
	s.Require().NoError(err)
	_, err = store.db.ExecContext(ctx, `CREATE TRIGGER reject_query_delete BEFORE DELETE ON query_preferences
		BEGIN SELECT RAISE(ABORT,'reject reset'); END`)
	s.Require().NoError(err)
	_, err = store.ResetRanking(ctx, id, 300)
	s.Error(err)
	after, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(before[id].Frecency.Score, after[id].Frecency.Score)
	prefs, err := store.LoadQueryPreferences(ctx, 300)
	s.Require().NoError(err)
	s.Equal(1, prefs.Len())
}

func (s *RankingResetSuite) TestGlobalResetPreservesCountsDatesAndDoesNotTouchOtherTables() {
	store, env := s.openStore()
	preferences := openTestPreferences(s.T(), env)
	ctx := context.Background()
	id := launchable.Identity{ProviderID: "desktop", ItemID: "history"}
	err := store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 100})
	s.Require().NoError(err)
	_, err = preferences.SetFavorite(ctx, id, true)
	s.Require().NoError(err)
	result, err := store.ResetRanking(ctx, launchable.Identity{}, 999)
	s.Require().NoError(err)
	stats := result.Statistics[id]
	s.Equal(int64(1), stats.Count)
	s.Equal(sql.NullInt64{Int64: 100, Valid: true}, stats.LastSuccess)
	s.Equal(frecency.Value{}, stats.Frecency)
	favorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Contains(favorites, id)
}
