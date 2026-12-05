package usage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/launchable"
)

type PreferenceMigrationSuite struct{ suite.Suite }

func TestPreferenceMigrationSuite(t *testing.T) { suite.Run(t, new(PreferenceMigrationSuite)) }

func (s *PreferenceMigrationSuite) environment() Environment {
	return Environment{StateHome: filepath.Join(s.T().TempDir(), "state")}
}

func (s *PreferenceMigrationSuite) openData(env Environment) *datadb.Store {
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.StateHome + ".data"})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	return data
}

func (s *PreferenceMigrationSuite) seedState11(env Environment) {
	ctx := context.Background()
	state, err := Open(ctx, env)
	s.Require().NoError(err)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "kept-history"}
	s.Require().NoError(state.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 1234}))
	s.Require().NoError(state.SaveWindowGeometry(ctx, WindowGeometry{
		X: 11, Y: 22, Width: 900, Height: 700, Positioned: true,
	}))
	for _, definition := range []string{createFavoritePreferences, createAliasPreferences, createBrowserPreference} {
		_, err = state.db.ExecContext(ctx, definition)
		s.Require().NoError(err)
	}
	_, err = state.db.ExecContext(ctx, "DROP TABLE preference_cutover")
	s.Require().NoError(err)
	_, err = state.db.ExecContext(ctx, `INSERT INTO favorite_preferences(provider_id,item_id,position)
		VALUES('desktop','unavailable-one',4),('plugin','unavailable-two',12)`)
	s.Require().NoError(err)
	_, err = state.db.ExecContext(ctx, `INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key)
		VALUES('missing-provider','missing-item','saved alias','saved alias')`)
	s.Require().NoError(err)
	_, err = state.db.ExecContext(ctx, "INSERT INTO browser_preference(id,desktop_id) VALUES(1,'missing.desktop')")
	s.Require().NoError(err)
	_, err = state.db.ExecContext(ctx, "PRAGMA user_version=11")
	s.Require().NoError(err)
	s.Require().NoError(state.Close(ctx))
}

func (s *PreferenceMigrationSuite) sourceDB(env Environment) *sql.DB {
	path, err := env.Path()
	s.Require().NoError(err)
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	db.SetMaxOpenConns(1)
	s.T().Cleanup(func() { s.NoError(db.Close()) })
	return db
}

func (s *PreferenceMigrationSuite) TestState11ImportRetiresOnlyPreferencesAndPreservesPositions() {
	ctx := context.Background()
	env := s.environment()
	s.seedState11(env)
	data := s.openData(env)
	preferences, err := OpenPreferences(ctx, data, env)
	s.Require().NoError(err)
	favorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{
		{ProviderID: "desktop", ItemID: "unavailable-one"},
		{ProviderID: "plugin", ItemID: "unavailable-two"},
	}, favorites)
	aliases, err := preferences.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Equal(Alias{Text: "saved alias", Key: "saved alias"},
		aliases[launchable.Identity{ProviderID: "missing-provider", ItemID: "missing-item"}])
	browser, err := preferences.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("missing.desktop", browser)
	s.Require().NoError(data.Read(ctx, func(tx *sql.Tx) error {
		var first, second int
		if queryErr := tx.QueryRowContext(ctx,
			"SELECT position FROM favorite_preferences WHERE item_id='unavailable-one'",
		).Scan(&first); queryErr != nil {
			return queryErr
		}
		if queryErr := tx.QueryRowContext(ctx,
			"SELECT position FROM favorite_preferences WHERE item_id='unavailable-two'",
		).Scan(&second); queryErr != nil {
			return queryErr
		}
		s.Equal(4, first)
		s.Equal(12, second)
		return nil
	}))
	var version, tables int
	s.Require().NoError(s.sourceDB(env).QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(13, version)
	s.Require().NoError(s.sourceDB(env).QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='table'
		AND name IN ('favorite_preferences','alias_preferences','browser_preference')`).Scan(&tables))
	s.Zero(tables)
	state, err := Open(ctx, env)
	s.Require().NoError(err)
	defer state.Close(ctx)
	stats, err := state.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), stats[launchable.Identity{ProviderID: "desktop", ItemID: "kept-history"}].Count)
	geometry, err := state.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: 11, Y: 22, Width: 900, Height: 700, Positioned: true}, geometry)
	// Completed DATA is authoritative and opens even with an invalid/missing STATE environment.
	reopened, err := OpenPreferences(ctx, data, Environment{})
	s.Require().NoError(err)
	favorites, err = reopened.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal(2, len(favorites))
}

func (s *PreferenceMigrationSuite) TestFrozenSourceRetriesAfterTargetImportRollback() {
	ctx := context.Background()
	env := s.environment()
	s.seedState11(env)
	data := s.openData(env)
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TRIGGER reject_import BEFORE INSERT ON favorite_preferences
			BEGIN SELECT RAISE(ABORT,'interrupt import'); END`)
		return err
	}))
	_, err := OpenPreferences(ctx, data, env)
	s.Error(err)
	var version int
	s.Require().NoError(s.sourceDB(env).QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(12, version)
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		_, triggerErr := tx.ExecContext(ctx, "DROP TRIGGER reject_import")
		return triggerErr
	}))
	preferences, err := OpenPreferences(ctx, data, env)
	s.Require().NoError(err)
	favorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Len(favorites, 2)
	s.Require().NoError(s.sourceDB(env).QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(13, version)
}

func (s *PreferenceMigrationSuite) TestMatchingPendingReceiptNeverReplaysSourceRows() {
	ctx := context.Background()
	env := s.environment()
	s.seedState11(env)
	data := s.openData(env)
	token := "committed-source-token"
	source := s.sourceDB(env)
	tx, err := source.BeginTx(ctx, nil)
	s.Require().NoError(err)
	_, err = tx.ExecContext(ctx, preferenceCutoverTable)
	s.Require().NoError(err)
	_, err = tx.ExecContext(ctx, "INSERT INTO preference_cutover VALUES(1,?,?)", token, data.FilePath())
	s.Require().NoError(err)
	s.Require().NoError(freezePreferences(ctx, tx))
	_, err = tx.ExecContext(ctx, "PRAGMA user_version=12")
	s.Require().NoError(err)
	s.Require().NoError(tx.Commit())
	// Simulate DATA's committed import followed by user edits before STATE retirement.
	s.Require().NoError(data.Write(ctx, func(target *sql.Tx) error {
		_, insertErr := target.ExecContext(ctx,
			"INSERT INTO alias_preferences VALUES('desktop','edited','new alias','new alias')")
		if insertErr != nil {
			return insertErr
		}
		_, insertErr = target.ExecContext(ctx, "INSERT INTO data_imports(source,token) VALUES(?,?)",
			preferenceImportReceipt, token)
		return insertErr
	}))
	preferences, err := OpenPreferences(ctx, data, env)
	s.Require().NoError(err)
	favorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Empty(favorites, "a removed favorite must not be replayed")
	aliases, err := preferences.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Equal(Alias{Text: "new alias", Key: "new alias"},
		aliases[launchable.Identity{ProviderID: "desktop", ItemID: "edited"}])
	var version int
	s.Require().NoError(source.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
	s.Equal(13, version)
}

func (s *PreferenceMigrationSuite) TestIndependentDataAndUnreadableOrMalformedSourcesFailSafely() {
	ctx := context.Background()
	s.Run("independent empty DATA", func() {
		env := s.environment()
		data := s.openData(env)
		_, err := OpenPreferences(ctx, data, env)
		s.Require().NoError(err)
		s.seedState11(env)
		_, err = OpenPreferences(ctx, data, env)
		s.ErrorContains(err, "initialized independently")
		var version int
		s.Require().NoError(s.sourceDB(env).QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
		s.Equal(11, version)
	})
	s.Run("read-only source", func() {
		env := s.environment()
		s.seedState11(env)
		path, err := env.Path()
		s.Require().NoError(err)
		s.Require().NoError(os.Chmod(path, 0o400))
		data := s.openData(env)
		_, openErr := OpenPreferences(ctx, data, env)
		s.Error(openErr)
		s.Require().NoError(os.Chmod(path, 0o600))
	})
	s.Run("unsupported source", func() {
		env := s.environment()
		s.seedState11(env)
		_, err := s.sourceDB(env).ExecContext(ctx, "PRAGMA user_version=10")
		s.Require().NoError(err)
		data := s.openData(env)
		_, openErr := OpenPreferences(ctx, data, env)
		s.Error(openErr)
		var version int
		s.Require().NoError(s.sourceDB(env).QueryRowContext(ctx, "PRAGMA user_version").Scan(&version))
		s.Equal(10, version)
	})
}

func (s *PreferenceMigrationSuite) TestLockedSourceRemainsRetryable() {
	ctx := context.Background()
	env := s.environment()
	s.seedState11(env)
	path, err := env.Path()
	s.Require().NoError(err)
	lock, err := sql.Open("sqlite", path+"?_busy_timeout=1000&_txlock=immediate")
	s.Require().NoError(err)
	lock.SetMaxOpenConns(1)
	defer lock.Close()
	lockTx, err := lock.BeginTx(ctx, nil)
	s.Require().NoError(err)
	_, err = lockTx.ExecContext(ctx, "UPDATE launch_usage SET launch_count=launch_count WHERE item_id='kept-history'")
	s.Require().NoError(err)
	data := s.openData(env)
	_, openErr := OpenPreferences(ctx, data, env)
	s.Error(openErr)
	s.Require().NoError(lockTx.Rollback())
	preferences, openErr := OpenPreferences(ctx, data, env)
	s.Require().NoError(openErr)
	favorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Len(favorites, 2)
}
