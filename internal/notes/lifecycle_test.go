package notes

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	_ "modernc.org/sqlite"
	"runix/internal/datadb"
	"runix/internal/usage"
)

type lifecycleSuite struct {
	suite.Suite
	ctx   context.Context
	data  *datadb.Store
	store *Store
	root  string
}

func TestLifecycleSuite(t *testing.T) { suite.Run(t, new(lifecycleSuite)) }

func (s *lifecycleSuite) SetupTest() {
	s.ctx = context.Background()
	s.root = s.T().TempDir()
	var err error
	s.data, err = datadb.Open(s.ctx, datadb.Environment{DataHome: filepath.Join(s.root, "data"), Home: s.root})
	s.Require().NoError(err)
	s.store, err = Open(s.ctx, s.data, nil)
	s.Require().NoError(err)
}

func (s *lifecycleSuite) TearDownTest() {
	s.Require().NoError(s.data.Close(s.ctx))
}

func (s *lifecycleSuite) TestSaveNoopConflictDeleteRestoreAndPurgeRetry() {
	note, err := s.store.Save(s.ctx, Note{Content: "# First\n\nbody"})
	s.Require().NoError(err)
	s.Equal("First", note.Title)
	s.Equal(int64(1), note.Revision)
	unchanged, err := s.store.Save(s.ctx, Note{ID: note.ID, Content: note.Content, Revision: note.Revision})
	s.Require().NoError(err)
	s.Equal(note.Revision, unchanged.Revision)
	s.Equal(note.UpdatedMS, unchanged.UpdatedMS)
	_, err = s.store.Save(s.ctx, Note{ID: note.ID, Content: "local", Revision: 0})
	var conflict *ConflictError
	s.ErrorAs(err, &conflict)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.True(deleted.DeletedMS.Valid)
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	s.Require().NoError(state.Close(s.ctx))
	err = s.store.Purge(s.ctx, note.ID, deleted.Revision, state)
	s.Error(err)
	s.True(errors.As(err, new(*CleanupError)))
	_, err = s.store.Get(s.ctx, note.ID)
	s.ErrorIs(err, ErrNotFound)
	state, err = usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	s.Require().NoError(s.store.RetryCleanup(s.ctx, note.ID, state))
	s.Require().NoError(state.Close(s.ctx))
	_, err = s.store.Get(s.ctx, note.ID)
	s.ErrorIs(err, ErrNotFound)
}

func (s *lifecycleSuite) TestRestoreAndPurgeSerializeAtExpectedRevision() {
	note, err := s.store.Save(s.ctx, Note{Content: "recover me"})
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	restored, err := s.store.Restore(s.ctx, note.ID, deleted.Revision)
	s.Require().NoError(err)
	s.False(restored.DeletedMS.Valid)
	err = s.store.Purge(s.ctx, note.ID, restored.Revision, nil)
	s.Error(err)
	active, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(restored.Revision, active.Revision)
}

func (s *lifecycleSuite) TestRestoreAndPurgeRaceHasOneSerializedOutcome() {
	note, err := s.store.Save(s.ctx, Note{Content: "race"})
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	defer func() { s.NoError(state.Close(s.ctx)) }()
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; _, raceErr := s.store.Restore(s.ctx, note.ID, deleted.Revision); results <- raceErr }()
	go func() { <-start; results <- s.store.Purge(s.ctx, note.ID, deleted.Revision, state) }()
	close(start)
	first, second := <-results, <-results
	if first == nil {
		s.ErrorIs(second, ErrNotFound)
	} else if second == nil {
		s.ErrorIs(first, ErrNotFound)
	} else {
		s.FailNow("exactly one lifecycle operation should commit", "restore: %v, purge: %v", first, second)
	}
	if _, getErr := s.store.Get(s.ctx, note.ID); getErr == nil {
		_, trashErr := s.store.GetDeleted(s.ctx, note.ID)
		s.ErrorIs(trashErr, ErrNotFound)
	} else {
		s.ErrorIs(getErr, ErrNotFound)
		_, trashErr := s.store.GetDeleted(s.ctx, note.ID)
		s.ErrorIs(trashErr, ErrNotFound)
	}
}

func (s *lifecycleSuite) TestCommittedNoteSurvivesOwnerRestart() {
	note, err := s.store.Save(s.ctx, Note{Content: "persisted"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Close(s.ctx))
	s.data, err = datadb.Open(s.ctx, datadb.Environment{DataHome: filepath.Join(s.root, "data"), Home: s.root})
	s.Require().NoError(err)
	s.store, err = Open(s.ctx, s.data, nil)
	s.Require().NoError(err)
	loaded, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(note, loaded)
}

func (s *lifecycleSuite) TestBlankDraftAndInvalidContentDoNotPersist() {
	draft, err := s.store.Save(s.ctx, Note{})
	s.Require().NoError(err)
	s.NotEmpty(draft.ID)
	_, err = s.store.Get(s.ctx, draft.ID)
	s.ErrorIs(err, ErrNotFound)
	_, err = s.store.Save(s.ctx, Note{Content: string([]byte{0xff})})
	s.Error(err)
	_, err = s.store.Save(s.ctx, Note{Content: string(make([]byte, 1<<20+1))})
	s.Error(err)
	canceled, cancel := context.WithCancel(s.ctx)
	cancel()
	_, err = s.store.Save(canceled, Note{ID: draft.ID, Content: "cancelled"})
	s.ErrorIs(err, context.Canceled)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var notesCount, indexCount int
		if err := tx.QueryRowContext(s.ctx, "SELECT count(*) FROM notes").Scan(&notesCount); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.ctx, "SELECT count(*) FROM notes_search").Scan(&indexCount); err != nil {
			return err
		}
		s.Zero(notesCount)
		s.Zero(indexCount)
		return nil
	}))
}

func (s *lifecycleSuite) TestEmptyNotesPersistAndNoopSaveDoesNotPublish() {
	var publications int
	s.store.changed = func(Change) { publications++ }
	note, err := s.store.Save(s.ctx, Note{Content: "first"})
	s.Require().NoError(err)
	s.Equal(1, publications)
	unchanged, err := s.store.Save(s.ctx, Note{ID: note.ID, Content: note.Content, Revision: note.Revision})
	s.Require().NoError(err)
	s.Equal(note.Revision, unchanged.Revision)
	s.Equal(note.UpdatedMS, unchanged.UpdatedMS)
	s.Equal(1, publications, "unchanged content must not publish")
	empty, err := s.store.Save(s.ctx, Note{
		ID: note.ID, Content: "", Revision: note.Revision,
		DeletedMS: sql.NullInt64{Int64: 42, Valid: true},
	})
	s.Require().NoError(err)
	s.Empty(empty.Content)
	s.False(empty.DeletedMS.Valid)
	s.Equal(note.Revision+1, empty.Revision)
	s.Equal(2, publications)
	loaded, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Empty(loaded.Content)
	s.Equal(empty.Revision, loaded.Revision)
}

func (s *lifecycleSuite) TestDuplicateCopiesOnlySourceContent() {
	note, err := s.store.Save(s.ctx, Note{Content: "source"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		if _, insertErr := tx.ExecContext(s.ctx,
			`INSERT INTO favorite_preferences(provider_id,item_id,position) VALUES('note',?,0)`,
			note.ID); insertErr != nil {
			return insertErr
		}
		if _, insertErr := tx.ExecContext(s.ctx,
			`INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key) `+
				`VALUES('note',?,'source alias','source alias')`, note.ID); insertErr != nil {
			return insertErr
		}
		return nil
	}))
	copy, err := s.store.Duplicate(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.NotEqual(note.ID, copy.ID)
	s.Equal(note.Content, copy.Content)
	s.Equal(note.Title, copy.Title)
	s.True(copy.CreatedMS > 0)
	s.Equal(copy.CreatedMS, copy.UpdatedMS)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var favorite, alias int
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM favorite_preferences WHERE provider_id='note' AND item_id=?`,
			copy.ID).Scan(&favorite); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM alias_preferences WHERE provider_id='note' AND item_id=?`,
			copy.ID).Scan(&alias); err != nil {
			return err
		}
		s.Zero(favorite)
		s.Zero(alias)
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM favorite_preferences WHERE provider_id='note' AND item_id=?`,
			note.ID).Scan(&favorite); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM alias_preferences WHERE provider_id='note' AND item_id=?`,
			note.ID).Scan(&alias); err != nil {
			return err
		}
		s.Equal(1, favorite)
		s.Equal(1, alias)
		return nil
	}))
}

func (s *lifecycleSuite) TestIndexWriteFailureRollsBackSourceAndRevision() {
	note, err := s.store.Save(s.ctx, Note{Content: "before"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		if _, dropErr := tx.ExecContext(s.ctx, `DROP TABLE notes_search`); dropErr != nil {
			return dropErr
		}
		_, createErr := tx.ExecContext(s.ctx, `CREATE TABLE notes_search(
			id TEXT NOT NULL,title TEXT NOT NULL,
			body TEXT NOT NULL CHECK(body != 'replacement')) STRICT`)
		return createErr
	}))
	_, err = s.store.Save(s.ctx, Note{ID: note.ID, Content: "replacement", Revision: note.Revision})
	s.Error(err)
	unchanged, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(note.Content, unchanged.Content)
	s.Equal(note.Revision, unchanged.Revision)
}

func (s *lifecycleSuite) TestExternalBusyWriteLeavesNoteUnchanged() {
	note, err := s.store.Save(s.ctx, Note{Content: "before busy"})
	s.Require().NoError(err)
	db, err := sql.Open("sqlite", s.data.FilePath())
	s.Require().NoError(err)
	defer func() { s.NoError(db.Close()) }()
	conn, err := db.Conn(s.ctx)
	s.Require().NoError(err)
	defer func() { s.NoError(conn.Close()) }()
	_, err = conn.ExecContext(s.ctx, "BEGIN IMMEDIATE")
	s.Require().NoError(err)
	_, saveErr := s.store.Save(s.ctx, Note{ID: note.ID, Content: "after busy", Revision: note.Revision})
	_, rollbackErr := conn.ExecContext(s.ctx, "ROLLBACK")
	s.Require().NoError(rollbackErr)
	s.Error(saveErr)
	unchanged, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(note.Content, unchanged.Content)
	s.Equal(note.Revision, unchanged.Revision)
}

func (s *lifecycleSuite) TestPurgeRemovesOnlyMatchingNotePreferences() {
	note, err := s.store.Save(s.ctx, Note{Content: "purge me"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		for _, row := range []struct {
			provider, item, alias, key string
			position                   int
		}{
			{"note", note.ID, "owned", "owned", 0}, {"other", note.ID, "other", "other", 1},
		} {
			if _, insertErr := tx.ExecContext(s.ctx,
				`INSERT INTO favorite_preferences(provider_id,item_id,position) VALUES(?,?,?)`,
				row.provider, row.item, row.position); insertErr != nil {
				return insertErr
			}
			if _, insertErr := tx.ExecContext(s.ctx,
				`INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key) VALUES(?,?,?,?)`,
				row.provider, row.item, row.alias, row.key); insertErr != nil {
				return insertErr
			}
		}
		return nil
	}))
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	err = s.store.Purge(s.ctx, note.ID, deleted.Revision, nil)
	var cleanup *CleanupError
	s.ErrorAs(err, &cleanup)
	s.Equal(note.ID, cleanup.ID)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var favorites, aliases int
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM favorite_preferences WHERE provider_id='note' AND item_id=?`,
			note.ID).Scan(&favorites); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM alias_preferences WHERE provider_id='note' AND item_id=?`,
			note.ID).Scan(&aliases); err != nil {
			return err
		}
		s.Zero(favorites)
		s.Zero(aliases)
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM favorite_preferences WHERE provider_id='other' AND item_id=?`,
			note.ID).Scan(&favorites); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM alias_preferences WHERE provider_id='other' AND item_id=?`,
			note.ID).Scan(&aliases); err != nil {
			return err
		}
		s.Equal(1, favorites)
		s.Equal(1, aliases)
		return nil
	}))
}

func (s *lifecycleSuite) TestWhitespaceDraftIsSkippedButExistingIDStillConflicts() {
	draft, err := s.store.Save(s.ctx, Note{Content: "\u2003\n\t"})
	s.Require().NoError(err)
	s.NotEmpty(draft.ID)
	_, err = s.store.Get(s.ctx, draft.ID)
	s.ErrorIs(err, ErrNotFound)
	existing, err := s.store.Save(s.ctx, Note{Content: "existing"})
	s.Require().NoError(err)
	_, err = s.store.Save(s.ctx, Note{ID: existing.ID, Content: " \u2003", Revision: 0})
	var conflict *ConflictError
	s.ErrorAs(err, &conflict)
	loaded, err := s.store.Get(s.ctx, existing.ID)
	s.Require().NoError(err)
	s.Equal(existing.Content, loaded.Content)
	s.Equal(existing.Revision, loaded.Revision)
}
