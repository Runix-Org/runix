package usage

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/querykey"
)

type QueryPreferenceSuite struct{ suite.Suite }

func TestQueryPreferenceSuite(t *testing.T) { suite.Run(t, new(QueryPreferenceSuite)) }

func (s *QueryPreferenceSuite) TestSelectionDecayCompetitorsAndPersistencePrivacy() {
	store := s.open(s.env())
	ctx := context.Background()
	key, ok := querykey.Prepare("  CAFÉ  app ")
	s.Require().True(ok)
	first := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	second := launchable.Identity{ProviderID: "desktop", ItemID: "two"}
	start := int64(1_700_000_000_000)
	view, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: first, TimeMS: start})
	s.Require().NoError(err)
	s.Equal(1, view.Len())
	view, err = store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: second, TimeMS: start})
	s.Require().NoError(err)
	competitor, found := view.Lookup(key, first)
	s.Require().True(found)
	s.Equal(start, competitor.LastSelectionMS)
	selected, found := view.Lookup(key, second)
	s.Require().True(found)
	s.Equal(float64(1), selected.Strength)
	later, err := store.SelectQueryPreference(ctx, QuerySelection{
		Key: key, Identity: second, TimeMS: start + queryHalfLifeMS,
	})
	s.Require().NoError(err)
	selected, found = later.Lookup(key, second)
	s.Require().True(found)
	s.InDelta(1.5, selected.Strength, .000001)
	competitor, found = later.Lookup(key, first)
	s.Require().True(found)
	s.Equal(start, competitor.LastSelectionMS)
	aged := selected.Effective(selected.ReferenceMS + queryHalfLifeMS)
	s.InDelta(.75, aged, .000001)
	var saved []byte
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT query_digest FROM query_preferences LIMIT 1").Scan(&saved))
	s.Equal(key[:], saved)
	var columns int
	s.Require().NoError(store.db.QueryRowContext(ctx,
		"SELECT count(*) FROM pragma_table_info('query_preferences') WHERE name IN "+
			"('query_digest','provider_id','item_id','strength','reference_ms','last_selection_ms')",
	).Scan(&columns))
	s.Equal(6, columns)
	loaded, err := store.LoadQueryPreferences(ctx, start+queryHalfLifeMS)
	s.Require().NoError(err)
	s.Equal(later.Len(), loaded.Len())
	got, found := loaded.Lookup(key, second)
	s.Require().True(found)
	s.Equal(selected, got)
	expiredCompetitor, err := store.LoadQueryPreferences(ctx, start+queryRetentionMS+1)
	s.Require().NoError(err)
	s.Equal(1, expiredCompetitor.Len())
	s.False(loadedContains(expiredCompetitor, key, first))
	s.True(loadedContains(expiredCompetitor, key, second))
}

func (s *QueryPreferenceSuite) TestRetentionAndScopedDeletionPreserveOtherState() {
	store := s.open(s.env())
	ctx := context.Background()
	key, ok := querykey.Prepare("editor")
	s.Require().True(ok)
	old := launchable.Identity{ProviderID: "desktop", ItemID: "old"}
	keep := launchable.Identity{ProviderID: "desktop", ItemID: "keep"}
	start := time.Now().Add(-time.Duration(queryRetentionMS) * time.Millisecond).UnixMilli()
	_, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: old, TimeMS: start})
	s.Require().NoError(err)
	_, err = store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: keep, TimeMS: time.Now().UnixMilli()})
	s.Require().NoError(err)
	loaded, err := store.LoadQueryPreferences(ctx, time.Now().UnixMilli())
	s.Require().NoError(err)
	s.Equal(1, loaded.Len())
	s.False(loadedContains(loaded, key, old))
	_, err = store.SetFavorite(ctx, keep, true)
	s.Require().NoError(err)
	_, err = store.DeleteQueryPreferences(ctx, keep)
	s.Require().NoError(err)
	favorites, err := store.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{keep}, favorites)
	otherKey, ok := querykey.Prepare("unrelated")
	s.Require().True(ok)
	_, err = store.SelectQueryPreference(ctx, QuerySelection{
		Key: otherKey, Identity: keep, TimeMS: time.Now().UnixMilli(),
	})
	s.Require().NoError(err)
	err = store.Increment(ctx, SuccessEvent{Identity: keep, UnixMS: time.Now().UnixMilli()})
	s.Require().NoError(err)
	_, err = store.ClearQueryPreferences(ctx)
	s.Require().NoError(err)
	cleared, err := store.LoadQueryPreferences(ctx, time.Now().UnixMilli())
	s.Require().NoError(err)
	s.Zero(cleared.Len())
	favorites, err = store.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{keep}, favorites)
	statistics, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), statistics[keep].Count)
}

func (s *QueryPreferenceSuite) TestExactQueryIndependenceAndOutOfOrderCap() {
	store := s.open(s.env())
	ctx := context.Background()
	identities := []launchable.Identity{
		{ProviderID: "desktop", ItemID: "c"},
		{ProviderID: "desktop", ItemID: "ca"},
		{ProviderID: "desktop", ItemID: "obs"},
		{ProviderID: "desktop", ItemID: "obsi"},
	}
	queries := []string{"c", "ca", "obs", "obsi"}
	start := int64(1_700_000_000_000)
	keys := make([]querykey.Key, len(queries))
	var prior *QueryPreferences
	for i, query := range queries {
		key, ok := querykey.Prepare(query)
		s.Require().True(ok)
		keys[i] = key
		var err error
		prior, err = store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: identities[i], TimeMS: start})
		s.Require().NoError(err)
	}
	s.Equal(4, prior.Len())
	for i := range keys {
		value, ok := prior.Lookup(keys[i], identities[i])
		s.Require().True(ok)
		s.Equal(float64(1), value.Strength)
	}
	late := start + queryHalfLifeMS
	_, err := store.SelectQueryPreference(ctx, QuerySelection{Key: keys[0], Identity: identities[0], TimeMS: late})
	s.Require().NoError(err)
	view, err := store.SelectQueryPreference(ctx, QuerySelection{Key: keys[0], Identity: identities[0], TimeMS: start})
	s.Require().NoError(err)
	value, ok := view.Lookup(keys[0], identities[0])
	s.Require().True(ok)
	s.Equal(late, value.ReferenceMS)
	s.Equal(late, value.LastSelectionMS)
	s.InDelta(2.0, value.Strength, .000001)
	for range 10 {
		view, err = store.SelectQueryPreference(ctx, QuerySelection{
			Key: keys[0], Identity: identities[0], TimeMS: late,
		})
		s.Require().NoError(err)
	}
	value, ok = view.Lookup(keys[0], identities[0])
	s.Require().True(ok)
	s.Equal(float64(4), value.Strength)
	s.Equal(4, view.Len())
	oldValue, ok := prior.Lookup(keys[0], identities[0])
	s.Require().True(ok)
	s.Equal(float64(1), oldValue.Strength)
}

func (s *QueryPreferenceSuite) TestPerQueryBoundKeepsSelectedAndWeakestTieIsDeterministic() {
	store := s.open(s.env())
	ctx := context.Background()
	key, ok := querykey.Prepare("many")
	s.Require().True(ok)
	tx, err := store.db.BeginTx(ctx, nil)
	s.Require().NoError(err)
	for i := range maxPairsPerQuery {
		_, err = tx.ExecContext(ctx, "INSERT INTO query_preferences VALUES(?,?,?,?,?,?)",
			key[:], "desktop", fmt.Sprintf("item-%02d", i), 4.0, int64(100), int64(100))
		s.Require().NoError(err)
	}
	s.Require().NoError(tx.Commit())
	selected := launchable.Identity{ProviderID: "desktop", ItemID: "selected"}
	view, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: selected, TimeMS: 100})
	s.Require().NoError(err)
	s.Equal(maxPairsPerQuery, view.Len())
	s.True(loadedContains(view, key, selected))
	s.False(loadedContains(view, key, launchable.Identity{ProviderID: "desktop", ItemID: "item-00"}))
	s.True(loadedContains(view, key, launchable.Identity{ProviderID: "desktop", ItemID: "item-01"}))
}

func (s *QueryPreferenceSuite) TestGlobalBoundAndIndependentStoreContention() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	tx, err := store.db.BeginTx(ctx, nil)
	s.Require().NoError(err)
	seededAt := time.Now().UnixMilli()
	statement, err := tx.PrepareContext(ctx, "INSERT INTO query_preferences VALUES(?,?,?,?,?,?)")
	s.Require().NoError(err)
	for i := uint32(1); i <= maxQueryPairs+1; i++ {
		var key querykey.Key
		binary.BigEndian.PutUint32(key[28:], i)
		_, err = statement.ExecContext(ctx, key[:], "desktop", "item", 1.0, seededAt, seededAt)
		s.Require().NoError(err)
	}
	s.Require().NoError(statement.Close())
	s.Require().NoError(tx.Commit())
	view, err := store.LoadQueryPreferences(ctx, seededAt)
	s.Require().NoError(err)
	s.Equal(maxQueryPairs, view.Len())
	var lowest querykey.Key
	binary.BigEndian.PutUint32(lowest[28:], 1)
	s.False(loadedContains(view, lowest, launchable.Identity{ProviderID: "desktop", ItemID: "item"}))
	contentionEnv := s.env()
	store = s.open(contentionEnv)
	other, err := Open(ctx, contentionEnv)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(other.Close(context.Background())) })
	key, ok := querykey.Prepare("concurrent")
	s.Require().True(ok)
	ids := []launchable.Identity{{ProviderID: "desktop", ItemID: "left"}, {ProviderID: "desktop", ItemID: "right"}}
	start := time.Now().UnixMilli()
	writeErrors := make([]error, len(ids))
	var wg sync.WaitGroup
	for i := range writeErrors {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			writer := store
			if i%2 != 0 {
				writer = other
			}
			_, writeErrors[i] = writer.SelectQueryPreference(ctx, QuerySelection{
				Key: key, Identity: ids[i%2], TimeMS: start,
			})
		}(i)
	}
	wg.Wait()
	for _, err := range writeErrors {
		s.Require().NoError(err)
	}
	view, err = store.LoadQueryPreferences(ctx, time.Now().UnixMilli())
	s.Require().NoError(err)
	s.True(loadedContains(view, key, ids[0]))
	s.True(loadedContains(view, key, ids[1]))
	left := mustQueryPreference(s.T(), view, key, ids[0])
	right := mustQueryPreference(s.T(), view, key, ids[1])
	s.ElementsMatch([]float64{1, .65}, []float64{left.Strength, right.Strength})
	view, err = other.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: ids[0], TimeMS: start})
	s.Require().NoError(err)
	s.InDelta(left.Strength+1, mustQueryPreference(s.T(), view, key, ids[0]).Strength, 1e-12)
	s.InDelta(right.Strength*.65, mustQueryPreference(s.T(), view, key, ids[1]).Strength, 1e-12)
}

func (s *QueryPreferenceSuite) TestVersionNineMigrationPreservesOtherState() {
	ctx := context.Background()
	env := s.env()
	store, err := Open(ctx, env)
	s.Require().NoError(err)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "kept"}
	s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 100}))
	_, err = store.SetFavorite(ctx, id, true)
	s.Require().NoError(err)
	s.Require().NoError(store.Close(ctx))
	path, err := env.Path()
	s.Require().NoError(err)
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, "DROP TABLE query_preferences; PRAGMA user_version=9")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	migrated, err := Open(ctx, env)
	s.Require().NoError(err)
	defer func() { s.NoError(migrated.Close(ctx)) }()
	stats, err := migrated.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), stats[id].Count)
	favorites, err := migrated.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{id}, favorites)
	var version int
	s.Require().NoError(migrated.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(11, version)
	var tables int
	s.Require().NoError(migrated.db.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_schema WHERE name='query_preferences' AND type='table'",
	).Scan(&tables))
	s.Equal(1, tables)
}

func (s *QueryPreferenceSuite) TestInvalidSavedValuesAreRejected() {
	for _, test := range []struct {
		name      string
		digest    []byte
		provider  string
		strength  float64
		reference int64
		last      int64
	}{
		{name: "zero digest", digest: make([]byte, 32), provider: "desktop", strength: 1},
		{name: "empty provider", digest: validDigest(), provider: "", strength: 1},
		{name: "negative strength", digest: validDigest(), provider: "desktop", strength: -1},
		{name: "future selection", digest: validDigest(), provider: "desktop", strength: 1, reference: 0, last: 1},
	} {
		s.Run(test.name, func() {
			ctx := context.Background()
			env := s.env()
			store, err := Open(ctx, env)
			s.Require().NoError(err)
			_, err = store.db.ExecContext(ctx, "PRAGMA ignore_check_constraints=ON")
			s.Require().NoError(err)
			_, err = store.db.ExecContext(ctx, "INSERT INTO query_preferences VALUES(?,?,?,?,?,?)",
				test.digest, test.provider, "bad", test.strength, test.reference, test.last)
			s.Require().NoError(err)
			s.Require().NoError(store.Close(ctx))
			_, err = Open(ctx, env)
			s.Error(err)
		})
	}
}

func validDigest() []byte {
	key, _ := querykey.Prepare("valid digest")
	return key[:]
}

func (s *QueryPreferenceSuite) TestWriteAndLoadPruningFailuresRollback() {
	ctx := context.Background()
	store := s.open(s.env())
	key, ok := querykey.Prepare("rollback")
	s.Require().True(ok)
	_, err := store.db.ExecContext(ctx, `CREATE TRIGGER reject_query_insert BEFORE INSERT ON query_preferences
		BEGIN SELECT RAISE(ABORT, 'reject query insert'); END`)
	s.Require().NoError(err)
	view, err := store.SelectQueryPreference(ctx, QuerySelection{
		Key: key, Identity: launchable.Identity{ProviderID: "desktop", ItemID: "blocked"}, TimeMS: 100,
	})
	s.Error(err)
	s.Nil(view)
	var count int
	s.Require().NoError(store.db.QueryRowContext(ctx, "SELECT count(*) FROM query_preferences").Scan(&count))
	s.Zero(count)
	_, err = store.db.ExecContext(ctx, "DROP TRIGGER reject_query_insert")
	s.Require().NoError(err)
	_, err = store.db.ExecContext(ctx, "INSERT INTO query_preferences VALUES(?,?,?,?,?,?)",
		key[:], "desktop", "expired", 1.0, int64(1), int64(1))
	s.Require().NoError(err)
	_, err = store.db.ExecContext(ctx, `CREATE TRIGGER reject_query_delete BEFORE DELETE ON query_preferences
		BEGIN SELECT RAISE(ABORT, 'reject query delete'); END`)
	s.Require().NoError(err)
	view, err = store.LoadQueryPreferences(ctx, queryRetentionMS+2)
	s.Error(err)
	s.Nil(view)
	s.Require().NoError(store.db.QueryRowContext(ctx, "SELECT count(*) FROM query_preferences").Scan(&count))
	s.Equal(1, count)
}

func (s *QueryPreferenceSuite) TestPreferencesPersistAcrossStoreRestart() {
	ctx := context.Background()
	env := s.env()
	store, err := Open(ctx, env)
	s.Require().NoError(err)
	key, ok := querykey.Prepare("restart query")
	s.Require().True(ok)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "saved"}
	view, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: id, TimeMS: 12345})
	s.Require().NoError(err)
	committed, ok := view.Lookup(key, id)
	s.Require().True(ok)
	s.Require().NoError(store.Close(ctx))
	reopened, err := Open(ctx, env)
	s.Require().NoError(err)
	defer func() { s.NoError(reopened.Close(ctx)) }()
	view, err = reopened.LoadQueryPreferences(ctx, 12345)
	s.Require().NoError(err)
	s.Equal(committed, mustQueryPreference(s.T(), view, key, id))
}

func mustQueryPreference(
	t *testing.T, view *QueryPreferences, key querykey.Key, id launchable.Identity,
) QueryPreference {
	t.Helper()
	value, ok := view.Lookup(key, id)
	if !ok {
		t.Fatal("saved query preference is missing")
	}
	return value
}

func (s *QueryPreferenceSuite) TestSignedTimestampExtremesDoNotOverflow() {
	store := s.open(s.env())
	ctx := context.Background()
	key, ok := querykey.Prepare("signed time")
	s.Require().True(ok)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "future"}
	_, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: id, TimeMS: math.MaxInt64})
	s.Require().NoError(err)
	view, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: id, TimeMS: math.MinInt64})
	s.Require().NoError(err)
	value, found := view.Lookup(key, id)
	s.Require().True(found)
	s.Equal(int64(math.MaxInt64), value.ReferenceMS)
	s.Equal(int64(math.MaxInt64), value.LastSelectionMS)
	s.InDelta(1, value.Strength, .000001)
	s.Equal(float64(1), (QueryPreference{Strength: 1, ReferenceMS: math.MaxInt64}).Effective(math.MinInt64))
	s.Zero((QueryPreference{Strength: 1, ReferenceMS: math.MinInt64}).Effective(math.MaxInt64))
}

func (s *QueryPreferenceSuite) TestIncompatibleQuerySchemaIsNotRepaired() {
	ctx := context.Background()
	env := s.env()
	store, err := Open(ctx, env)
	s.Require().NoError(err)
	s.Require().NoError(store.Close(ctx))
	path, err := env.Path()
	s.Require().NoError(err)
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, "DROP TABLE query_preferences; CREATE TABLE query_preferences(value TEXT) STRICT")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	_, err = Open(ctx, env)
	s.Error(err)
	db, err = sql.Open("sqlite", path)
	s.Require().NoError(err)
	defer func() { s.NoError(db.Close()) }()
	var columns int
	s.Require().NoError(db.QueryRowContext(ctx,
		"SELECT count(*) FROM pragma_table_info('query_preferences')").Scan(&columns))
	s.Equal(1, columns)
}

func loadedContains(p *QueryPreferences, key querykey.Key, id launchable.Identity) bool {
	_, ok := p.Lookup(key, id)
	return ok
}

func (s *QueryPreferenceSuite) env() Environment {
	return Environment{StateHome: s.T().TempDir() + "/state"}
}

func (s *QueryPreferenceSuite) open(env Environment) *Store {
	store, err := Open(context.Background(), env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(store.Close(context.Background())) })
	return store
}
