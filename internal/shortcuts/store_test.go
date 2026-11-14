package shortcuts

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
)

type StoreSuite struct{ suite.Suite }

func TestStoreSuite(t *testing.T) { suite.Run(t, new(StoreSuite)) }

func (s *StoreSuite) env() Environment {
	return Environment{DataHome: filepath.Join(s.T().TempDir(), "data")}
}

func (s *StoreSuite) open(env Environment) *Store {
	store, err := Open(context.Background(), env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(store.Close(context.Background())) })
	return store
}

func (s *StoreSuite) TestPathsPermissionsAndPersistence() {
	home := s.T().TempDir()
	env := Environment{DataHome: "relative", Home: home}
	path, err := env.Path()
	s.Require().NoError(err)
	s.Equal(filepath.Join(home, ".local", "share", "runix", "shortcuts.sqlite"), path)
	store := s.open(env)
	item, err := store.Create(context.Background(), Shortcut{
		Name: "  Café  ", URL: " https://example.test/path?q=1 ", Description: " note ", Private: true,
	})
	s.Require().NoError(err)
	s.Equal("Café", item.Name)
	s.Equal("https://example.test/path?q=1", item.URL)
	s.Equal("note", item.Description)
	s.Equal(int64(1), item.Revision)
	info, err := os.Stat(path)
	s.Require().NoError(err)
	s.Equal(os.FileMode(0o600), info.Mode().Perm())
	dirInfo, err := os.Stat(filepath.Dir(path))
	s.Require().NoError(err)
	s.Equal(os.FileMode(0o700), dirInfo.Mode().Perm())
	s.Require().NoError(store.Close(context.Background()))
	reopened := s.open(env)
	loaded, err := reopened.Load(context.Background())
	s.Require().NoError(err)
	s.Equal([]Shortcut{item}, loaded)
	loaded[0].Name = "mutated"
	again, err := reopened.Load(context.Background())
	s.Require().NoError(err)
	s.Equal("Café", again[0].Name)
}

func (s *StoreSuite) TestValidationUnicodeDuplicateAndURLBytes() {
	store := s.open(s.env())
	invalid := []Shortcut{
		{Name: "", URL: "https://example.test"},
		{Name: "two\nlines", URL: "https://example.test"},
		{Name: "name", Description: "bad\u2028line", URL: "https://example.test"},
		{Name: "name", URL: "//example.test/path"},
		{Name: "name", URL: "ftp://example.test"},
		{Name: "name", URL: "http:///path"},
		{Name: "name", URL: "https://example.test:bad/"},
		{Name: "name", URL: "https://example.test\n/path"},
	}
	for _, item := range invalid {
		s.Run(item.Name+item.URL, func() {
			_, err := store.Create(context.Background(), item)
			s.ErrorIs(err, ErrValidation)
		})
	}
	first, err := store.Create(context.Background(), Shortcut{
		Name: "  Straße  ", URL: "HTTPS://example.test/a%2Fb?x=1#f",
	})
	s.Require().NoError(err)
	s.Equal("HTTPS://example.test/a%2Fb?x=1#f", first.URL)
	_, err = store.Create(context.Background(), Shortcut{Name: "STRASSE", URL: "https://other.test"})
	s.ErrorIs(err, ErrDuplicateName)
	_, err = store.Create(context.Background(), Shortcut{Name: "e\u0301", URL: "https://example.test"})
	s.Require().NoError(err)
	_, err = store.Create(context.Background(), Shortcut{Name: "É", URL: "https://example.test"})
	s.ErrorIs(err, ErrDuplicateName)
}

func (s *StoreSuite) TestDuplicateRenameDoesNotChangeStoredRecord() {
	store := s.open(s.env())
	first, err := store.Create(context.Background(), Shortcut{Name: "First", URL: "https://one.test"})
	s.Require().NoError(err)
	second, err := store.Create(context.Background(), Shortcut{Name: "Second", URL: "https://two.test"})
	s.Require().NoError(err)
	second.Name = first.Name
	result, err := store.Update(context.Background(), second)
	s.ErrorIs(err, ErrDuplicateName)
	s.Empty(result.ID)
	loaded, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Len(loaded, 2)
	s.Equal("First", loaded[0].Name)
	s.Equal("Second", loaded[1].Name)
	s.Equal(int64(1), loaded[1].Revision)
}

func (s *StoreSuite) TestAtomicConcurrentNamesAndStaleRevisions() {
	env := s.env()
	left, right := s.open(env), s.open(env)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, store := range []*Store{left, right} {
		wg.Add(1)
		go func(store *Store) {
			defer wg.Done()
			_, err := store.Create(context.Background(), Shortcut{Name: "Shared", URL: "https://example.test"})
			results <- err
		}(store)
	}
	wg.Wait()
	close(results)
	success, duplicate := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrDuplicateName) {
			duplicate++
		} else {
			s.T().Errorf("unexpected create error: %v", err)
		}
	}
	s.Equal(1, success)
	s.Equal(1, duplicate)
	rows, err := left.Load(context.Background())
	s.Require().NoError(err)
	original := rows[0]
	changed := original
	changed.Name = "Renamed"
	updated, err := right.Update(context.Background(), changed)
	s.Require().NoError(err)
	s.Equal(original.ID, updated.ID)
	s.Equal(original.Revision+1, updated.Revision)
	_, err = left.Update(context.Background(), original)
	s.ErrorIs(err, ErrConflict)
	s.ErrorIs(left.Delete(context.Background(), original.ID, original.Revision), ErrConflict)
	s.NoError(left.Delete(context.Background(), updated.ID, updated.Revision))
	s.ErrorIs(right.Delete(context.Background(), updated.ID, updated.Revision), ErrConflict)
}

func (s *StoreSuite) TestSchemaRejectionAndRollback() {
	env := s.env()
	path, err := env.Path()
	s.Require().NoError(err)
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	_, err = db.ExecContext(context.Background(), `CREATE TABLE alien(value TEXT); PRAGMA user_version=1`)
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	_, err = Open(context.Background(), env)
	s.ErrorIs(err, ErrUnavailable)
	db, err = sql.Open("sqlite", path)
	s.Require().NoError(err)
	var count int
	s.Require().NoError(db.QueryRowContext(context.Background(),
		"SELECT count(*) FROM sqlite_schema WHERE name='alien'").Scan(&count))
	s.Equal(1, count)
	s.Require().NoError(db.Close())
	unsupported := s.env()
	unsupportedPath, err := unsupported.Path()
	s.Require().NoError(err)
	s.Require().NoError(os.MkdirAll(filepath.Dir(unsupportedPath), 0o700))
	db, err = sql.Open("sqlite", unsupportedPath)
	s.Require().NoError(err)
	_, err = db.ExecContext(context.Background(), "PRAGMA user_version=99")
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	_, err = Open(context.Background(), unsupported)
	s.ErrorIs(err, ErrUnavailable)
}

func (s *StoreSuite) TestPrivatePathRefusal() {
	dir := s.T().TempDir()
	target := filepath.Join(dir, "target")
	s.Require().NoError(os.WriteFile(target, []byte("keep"), 0o600))
	link := filepath.Join(dir, "runix")
	s.Require().NoError(os.Symlink(target, link))
	_, err := Open(context.Background(), Environment{DataHome: dir})
	s.ErrorIs(err, ErrUnavailable)
	data, err := os.ReadFile(target)
	s.Require().NoError(err)
	s.Equal("keep", string(data))
}

func (s *StoreSuite) TestFailedWritesDoNotPublishOrModifyRecords() {
	ctx := context.Background()
	store := s.open(s.env())
	item, err := store.Create(ctx, Shortcut{Name: "Original", URL: "https://one.test"})
	s.Require().NoError(err)
	_, err = store.db.ExecContext(ctx, "PRAGMA query_only=ON")
	s.Require().NoError(err)
	result, err := store.Create(ctx, Shortcut{Name: "Failed", URL: "https://two.test"})
	s.ErrorIs(err, ErrUnavailable)
	s.Empty(result.ID)
	changed := item
	changed.URL = "https://changed.test"
	result, err = store.Update(ctx, changed)
	s.ErrorIs(err, ErrUnavailable)
	s.Empty(result.ID)
	s.ErrorIs(store.Delete(ctx, item.ID, item.Revision), ErrUnavailable)
	_, err = store.db.ExecContext(ctx, "PRAGMA query_only=OFF")
	s.Require().NoError(err)
	rows, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal([]Shortcut{item}, rows)
	s.Require().NoError(store.Close(ctx))
	_, err = store.Load(ctx)
	s.ErrorIs(err, ErrClosed)
}

func (s *StoreSuite) TestMalformedSchemaAndContentAreNotRepaired() {
	for _, kind := range []string{"missing uniqueness", "invalid content", "corrupt"} {
		s.Run(kind, func() {
			ctx := context.Background()
			env := s.env()
			store := s.open(env)
			switch kind {
			case "missing uniqueness":
				_, err := store.db.ExecContext(ctx, "DROP TABLE shortcuts;"+
					strings.Replace(createTable, "name_key TEXT NOT NULL UNIQUE", "name_key TEXT NOT NULL", 1))
				s.Require().NoError(err)
			case "invalid content":
				_, err := store.db.ExecContext(ctx,
					"INSERT INTO shortcuts VALUES('bad',1,'Name','wrong-key','file:///bad','','',0)")
				s.Require().NoError(err)
			}
			s.Require().NoError(store.Close(ctx))
			path, err := env.Path()
			s.Require().NoError(err)
			if kind == "corrupt" {
				s.Require().NoError(os.WriteFile(path, []byte("not sqlite"), 0o600))
			}
			before, err := os.ReadFile(path)
			s.Require().NoError(err)
			opened, err := Open(ctx, env)
			s.ErrorIs(err, ErrUnavailable)
			s.Nil(opened)
			after, err := os.ReadFile(path)
			s.Require().NoError(err)
			s.Equal(before, after)
		})
	}
}

func (s *StoreSuite) TestUnchangedNameURLUpdateAndDeleteSurviveReopen() {
	ctx := context.Background()
	env := s.env()
	store := s.open(env)
	item, err := store.Create(ctx, Shortcut{Name: "A  B", URL: "https://one.test"})
	s.Require().NoError(err)
	item.URL = "https://two.test/path?q=1#fragment"
	item.BrowserID = "missing.desktop"
	updated, err := store.Update(ctx, item)
	s.Require().NoError(err)
	s.Equal(item.ID, updated.ID)
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	rows, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal([]Shortcut{updated}, rows)
	s.Require().NoError(store.Delete(ctx, updated.ID, updated.Revision))
	s.Require().NoError(store.Close(ctx))
	store = s.open(env)
	rows, err = store.Load(ctx)
	s.Require().NoError(err)
	s.Empty(rows)
}

func (s *StoreSuite) TestCanceledOperationsAndInvalidPathsDoNotWrite() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := s.open(s.env())
	_, err := store.Create(ctx, Shortcut{Name: "Canceled", URL: "https://example.test"})
	s.ErrorIs(err, context.Canceled)
	s.ErrorIs(store.Close(ctx), context.Canceled)
	rows, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Empty(rows)
	_, err = Open(context.Background(), Environment{DataHome: "relative", Home: "relative"})
	s.ErrorIs(err, ErrUnavailable)
	for _, item := range []Shortcut{
		{Name: "Bad URL", URL: "https://example.test/a b"},
		{Name: "\xff", URL: "https://example.test"},
		{Name: "Browser", URL: "https://example.test", BrowserID: "bad\n.desktop"},
	} {
		_, err = store.Create(context.Background(), item)
		s.ErrorIs(err, ErrValidation)
	}
}

func (s *StoreSuite) TestFinalSymlinkIsRefusedWithoutChangingTarget() {
	env := s.env()
	path, err := env.Path()
	s.Require().NoError(err)
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	target := filepath.Join(s.T().TempDir(), "target")
	s.Require().NoError(os.WriteFile(target, []byte("keep"), 0o600))
	s.Require().NoError(os.Symlink(target, path))
	_, err = Open(context.Background(), env)
	s.ErrorIs(err, ErrUnavailable)
	data, err := os.ReadFile(target)
	s.Require().NoError(err)
	s.Equal("keep", string(data))
}
