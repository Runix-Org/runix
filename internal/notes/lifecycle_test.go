package notes

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func (s *lifecycleSuite) TestSaveRequiresIndependentTitleAndAllowsEmptyContent() {
	_, err := s.store.Save(s.ctx, Note{Content: "body without a title"})
	s.ErrorIs(err, ErrInvalidTitle)

	note, err := s.store.Save(s.ctx, Note{Title: "  Project Notes  ", Content: "# Markdown heading"})
	s.Require().NoError(err)
	s.Equal("  Project Notes  ", note.Title)
	note.Content = "# A different heading"
	updated, err := s.store.Save(s.ctx, note)
	s.Require().NoError(err)
	s.Equal("  Project Notes  ", updated.Title)
	titleMatches, err := s.store.Search(s.ctx, SearchRequest{Query: "project notes"}, nil)
	s.Require().NoError(err)
	s.Require().Len(titleMatches, 1)
	s.Equal(note.ID, titleMatches[0].ID)
	bodyMatches, err := s.store.Search(s.ctx, SearchRequest{Query: "different heading"}, nil)
	s.Require().NoError(err)
	s.Require().Len(bodyMatches, 1)
	s.Equal(note.ID, bodyMatches[0].ID)

	empty, err := s.store.Save(s.ctx, Note{Title: "Empty body", Content: ""})
	s.Require().NoError(err)
	s.Empty(empty.Content)
	s.Equal("Empty body", empty.Title)
}

func (s *lifecycleSuite) TestOpenMigratesMissingTitlesToFallback() {
	note, err := s.store.Save(s.ctx, Note{Title: "Legacy title", Content: "legacy body"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		if _, noteErr := tx.ExecContext(s.ctx, `UPDATE notes SET title='' WHERE id=?`, note.ID); noteErr != nil {
			return noteErr
		}
		_, searchErr := tx.ExecContext(s.ctx, `UPDATE notes_search SET title='' WHERE id=?`, note.ID)
		if searchErr != nil {
			return searchErr
		}
		_, textErr := tx.ExecContext(s.ctx, `UPDATE notes_search_text SET title_norm='' WHERE id=?`, note.ID)
		return textErr
	}))

	_, err = Open(s.ctx, s.data, nil)
	s.Require().NoError(err)
	loaded, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal("Untitled Note", loaded.Title)
	matches, err := s.store.Search(s.ctx, SearchRequest{Query: "untitled note"}, nil)
	s.Require().NoError(err)
	s.Equal([]string{note.ID}, []string{matches[0].ID})
}

func (s *lifecycleSuite) TestSaveNoopConflictDeleteRestoreAndPurgeRetry() {
	note, err := s.store.Save(s.ctx, Note{Title: "First", Content: "# First\n\nbody"})
	s.Require().NoError(err)
	s.Equal("First", note.Title)
	s.Equal(int64(1), note.Revision)
	unchanged, err := s.store.Save(s.ctx, Note{
		ID: note.ID, Title: note.Title, Content: note.Content, Revision: note.Revision,
	})
	s.Require().NoError(err)
	s.Equal(note.Revision, unchanged.Revision)
	s.Equal(note.UpdatedMS, unchanged.UpdatedMS)
	_, err = s.store.Save(s.ctx, Note{ID: note.ID, Title: note.Title, Content: "local", Revision: 0})
	var conflict *ConflictError
	s.ErrorAs(err, &conflict)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.True(deleted.DeletedMS.Valid)
	s.Equal(note.UpdatedMS, deleted.UpdatedMS, "soft deletion is not a content update")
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
	s.Require().NoError(s.store.RetryPendingCleanup(s.ctx, state, 10))
	s.Require().NoError(state.Close(s.ctx))
	_, err = s.store.Get(s.ctx, note.ID)
	s.ErrorIs(err, ErrNotFound)
}

func (s *lifecycleSuite) TestRestoreAndPurgeSerializeAtExpectedRevision() {
	note, err := s.store.Save(s.ctx, Note{Title: "Recovery", Content: "recover me"})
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
	note, err := s.store.Save(s.ctx, Note{Title: "Race", Content: "race"})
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
	note, err := s.store.Save(s.ctx, Note{Title: "Persisted", Content: "persisted"})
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
	_, err := s.store.Save(s.ctx, Note{Content: ""})
	s.ErrorIs(err, ErrInvalidTitle)
	id, err := NewID()
	s.Require().NoError(err)
	_, err = s.store.Save(s.ctx, Note{Title: "Invalid UTF-8", Content: string([]byte{0xff})})
	s.Error(err)
	_, err = s.store.Save(s.ctx, Note{Title: "Oversized", Content: string(make([]byte, 1<<20+1))})
	s.Error(err)
	canceled, cancel := context.WithCancel(s.ctx)
	cancel()
	_, err = s.store.Save(canceled, Note{ID: id, Title: "Cancelled", Content: "cancelled"})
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
	note, err := s.store.Save(s.ctx, Note{Title: "First", Content: "first"})
	s.Require().NoError(err)
	s.Equal(1, publications)
	unchanged, err := s.store.Save(s.ctx, Note{
		ID: note.ID, Title: note.Title, Content: note.Content, Revision: note.Revision,
	})
	s.Require().NoError(err)
	s.Equal(note.Revision, unchanged.Revision)
	s.Equal(note.UpdatedMS, unchanged.UpdatedMS)
	s.Equal(1, publications, "unchanged content must not publish")
	empty, err := s.store.Save(s.ctx, Note{
		ID: note.ID, Title: note.Title, Content: "", Revision: note.Revision,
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
	note, err := s.store.Save(s.ctx, Note{Title: "Source", Content: "source"})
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
	note, err := s.store.Save(s.ctx, Note{Title: "Before", Content: "before"})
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
	note, err := s.store.Save(s.ctx, Note{Title: "Busy", Content: "before busy"})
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
	note, err := s.store.Save(s.ctx, Note{Title: "Purge", Content: "purge me"})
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

func (s *lifecycleSuite) TestWhitespaceContentCanBeSavedWithTitleButExistingIDStillConflicts() {
	draft, err := s.store.Save(s.ctx, Note{Title: "Whitespace body", Content: "\u2003\n\t"})
	s.Require().NoError(err)
	s.NotEmpty(draft.ID)
	loadedDraft, err := s.store.Get(s.ctx, draft.ID)
	s.Require().NoError(err)
	s.Equal("Whitespace body", loadedDraft.Title)
	existing, err := s.store.Save(s.ctx, Note{Title: "Existing", Content: "existing"})
	s.Require().NoError(err)
	_, err = s.store.Save(s.ctx, Note{ID: existing.ID, Title: existing.Title, Content: " \u2003", Revision: 0})
	var conflict *ConflictError
	s.ErrorAs(err, &conflict)
	loaded, err := s.store.Get(s.ctx, existing.ID)
	s.Require().NoError(err)
	s.Equal(existing.Content, loaded.Content)
	s.Equal(existing.Revision, loaded.Revision)
}

func (s *lifecycleSuite) TestTrashSearchAndCapturedRetentionConfirmation() {
	note, err := s.store.Save(s.ctx, Note{Title: "Retention target", Content: "# Retention target\n\nprivate content"})
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	old := time.Now().UTC().Add(-30 * 24 * time.Hour).UnixMilli()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=? WHERE id=?`, old, note.ID)
		return updateErr
	}))
	policy, err := s.store.Retention(s.ctx)
	s.Require().NoError(err)
	s.Equal(Retention30Days, policy)
	trash, err := s.store.ListTrash(s.ctx, "RETENTION", 0, 10)
	s.Require().NoError(err)
	s.Len(trash, 1)
	s.Empty(trash[0].Content, "trash search must not load Markdown")
	s.True(trash[0].DeletedMS.Valid)
	_, err = s.store.SetRetention(s.ctx, Retention7Days)
	var confirmation *RetentionConfirmationError
	s.ErrorAs(err, &confirmation)
	s.Equal(1, confirmation.Eligible)
	policy, err = s.store.Retention(s.ctx)
	s.Require().NoError(err)
	s.Equal(Retention30Days, policy, "cancel leaves preference unchanged")
	proposal, err := s.store.ProposeRetention(s.ctx, Retention7Days)
	s.Require().NoError(err)
	s.Len(proposal.Notes, 1)
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	s.Require().NoError(s.store.ConfirmRetention(s.ctx, proposal, state))
	s.Require().NoError(state.Close(s.ctx))
	policy, err = s.store.Retention(s.ctx)
	s.Require().NoError(err)
	s.Equal(Retention7Days, policy)
	_, err = s.store.GetDeleted(s.ctx, note.ID)
	s.ErrorIs(err, ErrNotFound)
	_ = deleted
}

func (s *lifecycleSuite) TestNeverRetentionAndStaleProposalAreNonDestructive() {
	note, err := s.store.Save(s.ctx, Note{Title: "Never target", Content: "# Never target"})
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=? WHERE id=?`,
			time.Now().UTC().Add(-365*24*time.Hour).UnixMilli(), note.ID)
		return updateErr
	}))
	_, err = s.store.SetRetention(s.ctx, RetentionNever)
	s.Require().NoError(err)
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	removed, err := s.store.RunRetention(s.ctx, state)
	s.Require().NoError(err)
	s.Zero(removed)
	proposal, err := s.store.ProposeRetention(s.ctx, Retention7Days)
	s.Require().NoError(err)
	s.Len(proposal.Notes, 1)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET revision=revision+1 WHERE id=?`, note.ID)
		return updateErr
	}))
	err = s.store.ConfirmRetention(s.ctx, proposal, state)
	var conflict *ConflictError
	s.ErrorAs(err, &conflict)
	policy, getErr := s.store.Retention(s.ctx)
	s.Require().NoError(getErr)
	s.Equal(RetentionNever, policy, "failed confirmation cannot commit preference")
	stillThere, getErr := s.store.GetDeleted(s.ctx, note.ID)
	s.Require().NoError(getErr)
	s.NotEqual(deleted.Revision, stillThere.Revision)
	s.Require().NoError(state.Close(s.ctx))
}

func (s *lifecycleSuite) TestPurgeRejectsActiveEditorSession() {
	note, err := s.store.Save(s.ctx, Note{Title: "Session guard", Content: "# Session guard"})
	s.Require().NoError(err)
	session, err := s.store.Editors().Open(s.ctx, note.ID)
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	err = s.store.PurgeBatch(s.ctx, []Note{deleted}, nil)
	s.ErrorContains(err, "active editor session")
	stillDeleted, err := s.store.GetDeleted(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(deleted.Revision, stillDeleted.Revision)
	s.Require().NoError(session.Close(s.ctx, true))
}

func (s *lifecycleSuite) TestPurgeBatchAcceptsMoreThanRetentionLimitAtomically() {
	captured := make([]Note, 0, trashBatchLimit+1)
	for range trashBatchLimit + 1 {
		note, err := s.store.Save(s.ctx, Note{Title: "Trash item", Content: "# Trash item"})
		s.Require().NoError(err)
		deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
		s.Require().NoError(err)
		captured = append(captured, deleted)
	}
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	s.Require().NoError(s.store.PurgeBatch(s.ctx, captured, state))
	s.Require().NoError(state.Close(s.ctx))
	for _, note := range captured {
		_, err := s.store.GetDeleted(s.ctx, note.ID)
		s.ErrorIs(err, ErrNotFound)
	}
}

func (s *lifecycleSuite) TestTrashSearchUsesUnicodeCasefoldAndNormalization() {
	matching, err := s.store.Save(s.ctx, Note{Title: "Ёлка Éclair", Content: "# Ёлка Éclair"})
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, matching.ID, matching.Revision)
	s.Require().NoError(err)
	unrelated, err := s.store.Save(s.ctx, Note{Title: "Other title", Content: "# Other title"})
	s.Require().NoError(err)
	_, err = s.store.SoftDelete(s.ctx, unrelated.ID, unrelated.Revision)
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=? WHERE id=?`,
			deleted.DeletedMS.Int64-10_000, matching.ID)
		return updateErr
	}))
	for _, query := range []string{"ЁЛКА", "e\u0301CLAIR"} {
		found, searchErr := s.store.ListTrash(s.ctx, query, 0, 10)
		s.Require().NoError(searchErr)
		s.Len(found, 1)
		s.Equal(matching.ID, found[0].ID)
	}
	page, err := s.store.ListTrash(s.ctx, "ёлка", 1, 10)
	s.Require().NoError(err)
	s.Empty(page, "offset applies after Unicode title filtering")
	captured, err := s.store.CaptureTrash(s.ctx, "Ёлка")
	s.Require().NoError(err)
	s.Len(captured, 1)
	s.Empty(captured[0].Content)
	newer, err := s.store.Save(s.ctx, Note{Title: "Ёлка later", Content: "# Ёлка later"})
	s.Require().NoError(err)
	newer, err = s.store.SoftDelete(s.ctx, newer.ID, newer.Revision)
	s.Require().NoError(err)
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	s.Require().NoError(s.store.PurgeBatch(s.ctx, captured, state))
	s.Require().NoError(state.Close(s.ctx))
	stillTrash, err := s.store.GetDeleted(s.ctx, newer.ID)
	s.Require().NoError(err)
	s.Equal(newer.Revision, stillTrash.Revision)
	_, err = s.store.ListTrash(s.ctx, string([]byte{0xff}), 0, 10)
	s.Error(err)
	_, err = s.store.CaptureTrash(s.ctx, strings.Repeat("x", 257))
	s.Error(err)
}

func (s *lifecycleSuite) TestRunRetentionCutoffSkipsNewerTrashAndWritesNoEmptyReceipt() {
	expired, err := s.store.Save(s.ctx, Note{Title: "Expired", Content: "# Expired"})
	s.Require().NoError(err)
	expired, err = s.store.SoftDelete(s.ctx, expired.ID, expired.Revision)
	s.Require().NoError(err)
	fresh, err := s.store.Save(s.ctx, Note{Title: "Fresh", Content: "# Fresh"})
	s.Require().NoError(err)
	fresh, err = s.store.SoftDelete(s.ctx, fresh.ID, fresh.Revision)
	s.Require().NoError(err)
	cutoff := retentionCutoff(Retention30Days, time.Now().UTC())
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		if _, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=? WHERE id=?`,
			cutoff-60_000, expired.ID); updateErr != nil {
			return updateErr
		}
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=? WHERE id=?`, cutoff+60_000, fresh.ID)
		return updateErr
	}))
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	removed, err := s.store.RunRetention(s.ctx, state)
	s.Require().NoError(err)
	s.Equal(1, removed)
	_, err = s.store.GetDeleted(s.ctx, expired.ID)
	s.ErrorIs(err, ErrNotFound)
	_, err = s.store.GetDeleted(s.ctx, fresh.ID)
	s.Require().NoError(err)
	removed, err = s.store.RunRetention(s.ctx, state)
	s.Require().NoError(err)
	s.Zero(removed)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var receipts int
		if err := tx.QueryRowContext(s.ctx, `SELECT count(*) FROM settings WHERE key=?`,
			cleanupSettingKey).Scan(&receipts); err != nil {
			return err
		}
		s.Zero(receipts)
		return nil
	}))
	s.Require().NoError(state.Close(s.ctx))
}

func (s *lifecycleSuite) TestRestoreRacesScheduledRetentionAtomically() {
	note, err := s.store.Save(s.ctx, Note{Title: "Restore race", Content: "# Restore race"})
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=? WHERE id=?`,
			time.Now().UTC().Add(-40*24*time.Hour).UnixMilli(), note.ID)
		return updateErr
	}))
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	start := make(chan struct{})
	restored := make(chan error, 1)
	purged := make(chan struct {
		count int
		err   error
	}, 1)
	go func() {
		<-start
		_, restoreErr := s.store.Restore(s.ctx, note.ID, deleted.Revision)
		restored <- restoreErr
	}()
	go func() {
		<-start
		count, purgeErr := s.store.RunRetention(s.ctx, state)
		purged <- struct {
			count int
			err   error
		}{count, purgeErr}
	}()
	close(start)
	restoreErr := <-restored
	purgeResult := <-purged
	s.Require().NoError(purgeResult.err)
	if restoreErr == nil {
		active, getErr := s.store.Get(s.ctx, note.ID)
		s.Require().NoError(getErr)
		s.False(active.DeletedMS.Valid)
		s.Zero(purgeResult.count)
	} else {
		if errors.Is(restoreErr, ErrNotFound) && purgeResult.count == 0 {
			purgeResult.count, purgeResult.err = s.store.RunRetention(s.ctx, state)
			s.Require().NoError(purgeResult.err)
		}
		s.ErrorIs(restoreErr, ErrNotFound)
		s.Equal(1, purgeResult.count)
		_, getErr := s.store.GetDeleted(s.ctx, note.ID)
		s.ErrorIs(getErr, ErrNotFound)
	}
	s.Require().NoError(state.Close(s.ctx))
}

func (s *lifecycleSuite) TestPurgePublishesAfterReleasingEditorAdmission() {
	note, err := s.store.Save(s.ctx, Note{Title: "Notification lock", Content: "# Notification lock"})
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.root, "state"), Home: s.root})
	s.Require().NoError(err)
	s.store.changed = func(Change) { _ = s.store.Editors() }
	finished := make(chan error, 1)
	go func() { finished <- s.store.PurgeBatch(s.ctx, []Note{deleted}, state) }()
	select {
	case err := <-finished:
		s.Require().NoError(err)
	case <-time.After(time.Second):
		s.FailNow("purge notification blocked on editor admission")
	}
	s.Require().NoError(state.Close(s.ctx))
}
