package shortcuts

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
)

type StoreSuite struct{ suite.Suite }

func TestStoreSuite(t *testing.T) { suite.Run(t, new(StoreSuite)) }

func (s *StoreSuite) env() datadb.Environment {
	return datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")}
}

func (s *StoreSuite) owner(env datadb.Environment) *datadb.Store {
	owner, err := datadb.Open(context.Background(), env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(owner.Close(context.Background())) })
	return owner
}

func (s *StoreSuite) open(owner *datadb.Store) *Store {
	store, err := Open(context.Background(), owner)
	s.Require().NoError(err)
	return store
}

func (s *StoreSuite) TestPathsPermissionsAndPersistence() {
	home := s.T().TempDir()
	env := datadb.Environment{DataHome: "relative", Home: home}
	path, err := env.Path()
	s.Require().NoError(err)
	s.Equal(filepath.Join(home, ".local", "share", "runix", "db.sqlite"), path)
	owner := s.owner(env)
	store := s.open(owner)
	item, err := store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID,
		Name:    "  Café  ", URL: " https://example.test/path?q=1 ", Description: " note ", Private: true,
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
	s.Require().NoError(owner.Close(context.Background()))
	owner = s.owner(env)
	loaded, err := s.open(owner).Load(context.Background())
	s.Require().NoError(err)
	s.Equal([]Shortcut{item}, loaded)
	loaded[0].Name = "mutated"
	again, err := s.open(owner).Load(context.Background())
	s.Require().NoError(err)
	s.Equal("Café", again[0].Name)
}

func (s *StoreSuite) TestValidationUnicodeDuplicateAndURLBytes() {
	store := s.open(s.owner(s.env()))
	for _, item := range []Shortcut{
		{GroupID: GeneralGroupID, Name: "", URL: "https://example.test"},
		{GroupID: GeneralGroupID, Name: "two\nlines", URL: "https://example.test"},
		{GroupID: GeneralGroupID, Name: "name", Description: "bad\u2028line", URL: "https://example.test"},
		{GroupID: GeneralGroupID, Name: "name", URL: "//example.test/path"},
		{GroupID: GeneralGroupID, Name: "name", URL: "ftp://example.test"},
		{GroupID: GeneralGroupID, Name: "name", URL: "http:///path"},
		{GroupID: GeneralGroupID, Name: "name", URL: "https://example.test:bad/"},
		{GroupID: GeneralGroupID, Name: "name", URL: "https://example.test\n/path"},
	} {
		_, err := store.Create(context.Background(), item)
		s.ErrorIs(err, ErrValidation)
	}
	first, err := store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "  Straße  ", URL: "HTTPS://example.test/a%2Fb?x=1#f",
	})
	s.Require().NoError(err)
	s.Equal("HTTPS://example.test/a%2Fb?x=1#f", first.URL)
	_, err = store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "STRASSE", URL: "https://other.test",
	})
	s.ErrorIs(err, ErrDuplicateName)
	_, err = store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "e\u0301", URL: "https://example.test",
	})
	s.Require().NoError(err)
	_, err = store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "É", URL: "https://example.test",
	})
	s.ErrorIs(err, ErrDuplicateName)
}

func (s *StoreSuite) TestDuplicateRenameDoesNotChangeStoredRecord() {
	store := s.open(s.owner(s.env()))
	first, err := store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "First", URL: "https://one.test",
	})
	s.Require().NoError(err)
	second, err := store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "Second", URL: "https://two.test",
	})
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
	owner := s.owner(s.env())
	left, right := s.open(owner), s.open(owner)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, store := range []*Store{left, right} {
		wg.Add(1)
		go func(store *Store) {
			defer wg.Done()
			_, err := store.Create(context.Background(), Shortcut{
				GroupID: GeneralGroupID, Name: "Shared", URL: "https://example.test",
			})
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
	for _, setup := range []func(*sql.Tx) error{
		func(tx *sql.Tx) error {
			_, err := tx.ExecContext(s.T().Context(), `CREATE TABLE alien(value TEXT); PRAGMA user_version=1`)
			return err
		},
		func(tx *sql.Tx) error {
			_, err := tx.ExecContext(s.T().Context(), "PRAGMA user_version=99")
			return err
		},
	} {
		env := s.env()
		owner := s.owner(env)
		s.Require().NoError(owner.Write(context.Background(), setup))
		s.Require().NoError(owner.Close(context.Background()))
		_, err := datadb.Open(context.Background(), env)
		s.Error(err)
	}
}

func (s *StoreSuite) TestPrivatePathRefusal() {
	dir := s.T().TempDir()
	target := filepath.Join(dir, "target")
	s.Require().NoError(os.WriteFile(target, []byte("keep"), 0o600))
	s.Require().NoError(os.Symlink(target, filepath.Join(dir, "runix")))
	_, err := datadb.Open(context.Background(), datadb.Environment{DataHome: dir})
	s.Error(err)
	data, err := os.ReadFile(target)
	s.Require().NoError(err)
	s.Equal("keep", string(data))
}

func (s *StoreSuite) TestFailedWritesDoNotPublishOrModifyRecords() {
	ctx := context.Background()
	owner := s.owner(s.env())
	store := s.open(owner)
	item, err := store.Create(ctx, Shortcut{GroupID: GeneralGroupID, Name: "Original", URL: "https://one.test"})
	s.Require().NoError(err)
	s.Require().NoError(owner.Write(ctx, func(tx *sql.Tx) error {
		for _, operation := range []string{"INSERT", "UPDATE", "DELETE"} {
			_, triggerErr := tx.ExecContext(ctx, "CREATE TRIGGER reject_"+operation+" BEFORE "+operation+
				" ON shortcuts BEGIN SELECT RAISE(ABORT, 'rejected'); END")
			if triggerErr != nil {
				return triggerErr
			}
		}
		return nil
	}))
	result, err := store.Create(ctx, Shortcut{GroupID: GeneralGroupID, Name: "Failed", URL: "https://two.test"})
	s.ErrorIs(err, ErrUnavailable)
	s.Empty(result.ID)
	changed := item
	changed.URL = "https://changed.test"
	result, err = store.Update(ctx, changed)
	s.ErrorIs(err, ErrUnavailable)
	s.Empty(result.ID)
	s.ErrorIs(store.Delete(ctx, item.ID, item.Revision), ErrUnavailable)
	rows, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal([]Shortcut{item}, rows)
}

func (s *StoreSuite) TestMalformedSchemaAndContentAreNotRepaired() {
	for _, kind := range []string{"missing uniqueness", "invalid content", "corrupt"} {
		s.Run(kind, func() {
			ctx := context.Background()
			env := s.env()
			owner := s.owner(env)
			_ = s.open(owner)
			if kind != "corrupt" {
				err := owner.Write(ctx, func(tx *sql.Tx) error {
					if kind == "missing uniqueness" {
						if _, err := tx.ExecContext(ctx, "DROP TABLE shortcuts"); err != nil {
							return err
						}
						_, err := tx.ExecContext(ctx, "CREATE TABLE shortcuts(id TEXT PRIMARY KEY, revision INTEGER)")
						return err
					}
					_, err := tx.ExecContext(ctx,
						"INSERT INTO shortcuts(id,revision,name,name_key,url,description,browser_id,private,group_id) "+
							"VALUES('bad',1,'Name','wrong-key','file:///bad','','',0,'general')")
					return err
				})
				s.Require().NoError(err)
				if kind == "missing uniqueness" {
					s.Require().NoError(owner.Close(ctx))
					_, err = datadb.Open(ctx, env)
					s.Error(err)
					return
				}
			} else {
				path, err := env.Path()
				s.Require().NoError(err)
				s.Require().NoError(owner.Close(ctx))
				s.Require().NoError(os.WriteFile(path, []byte("not sqlite"), 0o600))
			}
			if kind == "corrupt" {
				_, err := datadb.Open(ctx, env)
				s.Error(err)
				return
			}
			_, err := Open(ctx, owner)
			s.ErrorIs(err, ErrUnavailable)
		})
	}
}

func (s *StoreSuite) TestUnchangedNameURLUpdateAndDeleteSurviveReopen() {
	ctx := context.Background()
	env := s.env()
	owner := s.owner(env)
	store := s.open(owner)
	item, err := store.Create(ctx, Shortcut{GroupID: GeneralGroupID, Name: "A  B", URL: "https://one.test"})
	s.Require().NoError(err)
	item.URL = "https://two.test/path?q=1#fragment"
	item.BrowserID = "missing.desktop"
	updated, err := store.Update(ctx, item)
	s.Require().NoError(err)
	s.Equal(item.ID, updated.ID)
	s.Require().NoError(owner.Close(ctx))
	owner = s.owner(env)
	store = s.open(owner)
	rows, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal([]Shortcut{updated}, rows)
	s.Require().NoError(store.Delete(ctx, updated.ID, updated.Revision))
	s.Require().NoError(owner.Close(ctx))
	owner = s.owner(env)
	rows, err = s.open(owner).Load(ctx)
	s.Require().NoError(err)
	s.Empty(rows)
}

func (s *StoreSuite) TestCanceledOperationsAndInvalidPathsDoNotWrite() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := s.open(s.owner(s.env()))
	_, err := store.Create(ctx, Shortcut{GroupID: GeneralGroupID, Name: "Canceled", URL: "https://example.test"})
	s.ErrorIs(err, context.Canceled)
	rows, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Empty(rows)
	_, err = datadb.Open(context.Background(), datadb.Environment{DataHome: "relative", Home: "relative"})
	s.Error(err)
	for _, item := range []Shortcut{
		{GroupID: GeneralGroupID, Name: "Bad URL", URL: "https://example.test/a b"},
		{GroupID: GeneralGroupID, Name: "\xff", URL: "https://example.test"},
		{GroupID: GeneralGroupID, Name: "Browser", URL: "https://example.test", BrowserID: "bad\n.desktop"},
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
	_, err = datadb.Open(context.Background(), env)
	s.Error(err)
	data, err := os.ReadFile(target)
	s.Require().NoError(err)
	s.Equal("keep", string(data))
}
