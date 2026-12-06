package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
)

type mediaSuite struct {
	suite.Suite
	ctx   context.Context
	data  *datadb.Store
	store *Store
}

func TestMediaSuite(t *testing.T) { suite.Run(t, new(mediaSuite)) }

func (s *mediaSuite) SetupTest() {
	s.ctx = context.Background()
	root := s.T().TempDir()
	data, err := datadb.Open(s.ctx, datadb.Environment{DataHome: filepath.Join(root, "data"), Home: root})
	s.Require().NoError(err)
	s.data = data
	store, err := Open(data)
	s.Require().NoError(err)
	s.store = store
}

func (s *mediaSuite) TearDownTest() {
	if s.data != nil {
		s.Require().NoError(s.data.Close(s.ctx))
	}
}

func (s *mediaSuite) addNote(id string) {
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.ctx,
			`INSERT INTO notes(id,content,title,created_ms,updated_ms,revision) VALUES(?, '', 'note', 1, 1, 1)`, id)
		return err
	}))
}

func (s *mediaSuite) put(noteID, attachmentID string, p Prepared) Object {
	var object Object
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		var err error
		object, err = s.store.PutOrReuse(s.ctx, tx, p)
		if err != nil {
			return err
		}
		return s.store.Attach(s.ctx, tx, noteID, attachmentID, object.ID, "image.png", time.Now().UnixMilli())
	}))
	return object
}

func (s *mediaSuite) TestConcurrentExactByteDedupAndScopedReads() {
	bytes := []byte("immutable png payload")
	prepared, err := Prepare(bytes, "png", 2, 3)
	s.Require().NoError(err)
	bytes[0] = 'X'
	s.addNote("note-a")
	s.addNote("note-b")
	const workers = 8
	objects := make([]Object, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := range objects {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			note, attachment := "note-a", fmt.Sprintf("attachment-%d", i)
			if i%2 != 0 {
				note = "note-b"
			}
			errs[i] = s.data.Write(s.ctx, func(tx *sql.Tx) error {
				object, putErr := s.store.PutOrReuse(s.ctx, tx, prepared)
				if putErr == nil {
					putErr = s.store.Attach(s.ctx, tx, note, attachment, object.ID, "", 100)
				}
				objects[i] = object
				return putErr
			})
		}(i)
	}
	wg.Wait()
	for _, writeErr := range errs {
		s.Require().NoError(writeErr)
	}
	for _, object := range objects {
		s.Require().Equal(objects[0].ID, object.ID)
	}
	meta, err := s.store.Resolve(s.ctx, "note-a", "attachment-1")
	s.ErrorIs(err, ErrNotFound)
	s.Empty(meta.ID)
	meta, err = s.store.Resolve(s.ctx, "note-a", "attachment-0")
	s.Require().NoError(err)
	s.Equal(objects[0].ID, meta.ID)
	s.Equal("png", meta.Format)
	list, err := s.store.List(s.ctx, "note-a")
	s.Require().NoError(err)
	s.Len(list, 4)
	s.NotEmpty(list[0].SHA256)
	payload, release, err := s.store.Read(s.ctx, "note-a", "attachment-0")
	s.Require().NoError(err)
	defer release()
	s.Equal([]byte("immutable png payload"), payload)
}

func (s *mediaSuite) TestTransactionRollbackMetadataConflictAndStagingBounds() {
	s.addNote("note-a")
	prepared, err := Prepare([]byte("blob"), "png", 1, 1)
	s.Require().NoError(err)
	rollback := errors.New("rollback")
	err = s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, e := s.store.PutOrReuse(s.ctx, tx, prepared)
		if e != nil {
			return e
		}
		return rollback
	})
	s.ErrorIs(err, rollback)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var n int
		queryErr := tx.QueryRowContext(s.ctx, `SELECT count(*) FROM media_objects`).Scan(&n)
		s.Equal(0, n)
		return queryErr
	}))
	object := s.put("note-a", "attachment-a", prepared)
	conflict, err := Prepare([]byte("blob"), "jpeg", 1, 1)
	s.Require().NoError(err)
	s.Error(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, putErr := s.store.PutOrReuse(s.ctx, tx, conflict)
		return putErr
	}))
	staged, err := s.store.Stage(s.ctx, prepared)
	s.Require().NoError(err)
	staged2, err := Open(s.data)
	s.Require().NoError(err)
	same, err := staged2.Stage(s.ctx, prepared)
	s.Require().NoError(err)
	s.Equal(int64(8), s.store.runtime.StagedBytes)
	var stagedObject Object
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		var err error
		stagedObject, err = staged2.PutStaged(s.ctx, tx, staged)
		return err
	}))
	s.Equal(object.ID, stagedObject.ID)
	staged.Release()
	staged.Release()
	same.Release()
	s.Equal(int64(0), s.store.runtime.StagedBytes)
	_ = object
}

func (s *mediaSuite) TestSessionHoldGraceAndBoundedCollection() {
	s.addNote("draft-id")
	release, err := s.store.HoldNote(s.ctx, "draft-id")
	s.Require().NoError(err)
	prepared, err := Prepare([]byte("gc bytes"), "png", 1, 1)
	s.Require().NoError(err)
	object := s.put("draft-id", "attachment-a", prepared)
	detached := time.Now().Add(-48 * time.Hour).UnixMilli()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, detachErr := tx.ExecContext(s.ctx,
			`UPDATE note_attachments SET detached_ms=? WHERE id=?`, detached, "attachment-a")
		return detachErr
	}))
	now := time.Now().UnixMilli()
	payload, releaseRead, err := s.store.Read(s.ctx, "draft-id", "attachment-a")
	s.Require().NoError(err)
	s.Equal([]byte("gc bytes"), payload)
	deleted, objects, err := s.store.CollectUnused(s.ctx, now, 1, 1)
	s.Require().NoError(err)
	s.Zero(deleted)
	s.Zero(objects)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, createErr := tx.ExecContext(s.ctx, `CREATE TRIGGER fail_hold_release BEFORE UPDATE ON note_attachments `+
			`WHEN OLD.id='attachment-a' BEGIN SELECT RAISE(ABORT,'release failed'); END`)
		return createErr
	}))
	s.Error(release.Release())
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, dropErr := tx.ExecContext(s.ctx, `DROP TRIGGER fail_hold_release`)
		return dropErr
	}))
	s.Require().NoError(release.Release())
	deleted, objects, err = s.store.CollectUnused(s.ctx, now+int64(48*time.Hour/time.Millisecond), 1, 1)
	s.Require().NoError(err)
	s.Zero(deleted)
	s.Zero(objects)
	releaseRead()
	deleted, objects, err = s.store.CollectUnused(s.ctx, now+int64(48*time.Hour/time.Millisecond), 1, 1)
	s.Require().NoError(err)
	s.Equal(1, deleted)
	s.Equal(1, objects)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var n int
		err := tx.QueryRowContext(s.ctx, `SELECT count(*) FROM media_blobs WHERE media_id=?`, object.ID).Scan(&n)
		s.Zero(n)
		return err
	}))
}

func (s *mediaSuite) TestBatchHoldReleaseIsAtomicAndRetryable() {
	for _, noteID := range []string{"batch-a", "batch-b"} {
		s.addNote(noteID)
	}
	prepared, err := Prepare([]byte("batch hold payload"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("batch-a", "batch-attachment-a", prepared)
	s.put("batch-b", "batch-attachment-b", prepared)
	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, detachErr := tx.ExecContext(s.ctx,
			`UPDATE note_attachments SET detached_ms=? WHERE id IN ('batch-attachment-a','batch-attachment-b')`, old)
		return detachErr
	}))
	holdA, err := s.store.HoldNote(s.ctx, "batch-a")
	s.Require().NoError(err)
	holdB, err := s.store.HoldNote(s.ctx, "batch-b")
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, createErr := tx.ExecContext(s.ctx,
			`CREATE TRIGGER fail_second_hold_release BEFORE UPDATE ON note_attachments `+
				`WHEN OLD.id='batch-attachment-b' BEGIN SELECT RAISE(ABORT,'release failed'); END`)
		return createErr
	}))
	s.Error(s.store.ReleaseNoteHolds(s.ctx, holdA, holdB))
	s.Equal(2, s.store.runtime.HoldCount)
	s.Equal(1, s.store.runtime.NoteHolds["batch-a"])
	s.Equal(1, s.store.runtime.NoteHolds["batch-b"])
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, dropErr := tx.ExecContext(s.ctx, `DROP TRIGGER fail_second_hold_release`)
		return dropErr
	}))
	s.Require().NoError(s.store.ReleaseNoteHolds(s.ctx, holdA, holdB))
	s.Zero(s.store.runtime.HoldCount)
	s.Empty(s.store.runtime.NoteHolds)
	s.Require().NoError(holdA.Release())
	s.Require().NoError(holdB.Release())
	deleted, _, err := s.store.CollectUnused(s.ctx, time.Now().Add(time.Hour).UnixMilli(), 128, 64)
	s.Require().NoError(err)
	s.Zero(deleted, "successful batch release starts a new detached grace period")
}

func (s *mediaSuite) TestGCFailsClosedForUnknownMediaForeignKey() {
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.ctx, `CREATE TABLE unexpected_media_owner(id TEXT REFERENCES MEDIA_OBJECTS(id))`)
		return err
	}))
	_, _, err := s.store.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
	s.Error(err)
}

func (s *mediaSuite) TestCollectionBatchAndDatabaseIntegrity() {
	for i := range 3 {
		noteID, attachmentID := fmt.Sprintf("batch-note-%d", i), fmt.Sprintf("batch-attachment-%d", i)
		s.addNote(noteID)
		prepared, err := Prepare([]byte(fmt.Sprintf("batch payload %d", i)), "png", 1, 1)
		s.Require().NoError(err)
		s.put(noteID, attachmentID, prepared)
		s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(s.ctx, `UPDATE note_attachments SET detached_ms=? WHERE id=?`,
				time.Now().Add(-48*time.Hour).UnixMilli(), attachmentID)
			return err
		}))
	}
	deleted, objects, err := s.store.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
	s.Require().NoError(err)
	s.Equal(1, deleted)
	s.Equal(1, objects)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var links, remaining int
		var integrity string
		if err := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM note_attachments WHERE detached_ms IS NOT NULL`).Scan(&links); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.ctx, `SELECT count(*) FROM media_objects`).Scan(&remaining); err != nil {
			return err
		}
		if err := tx.QueryRowContext(s.ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
			return err
		}
		s.Equal(2, links)
		s.Equal(2, remaining)
		s.Equal("ok", integrity)
		rows, err := tx.QueryContext(s.ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			return err
		}
		defer rows.Close()
		s.False(rows.Next())
		return rows.Err()
	}))
}

func (s *mediaSuite) TestCollectReportsOnlyDeletedObjectBytesAndHonorsBackgroundDeferral() {
	s.addNote("byte-note-a")
	s.addNote("byte-note-b")
	first, err := Prepare([]byte("logical-size"), "png", 1, 1)
	s.Require().NoError(err)
	shared := s.put("byte-note-a", "byte-link-a", first)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		return s.store.Attach(s.ctx, tx, "byte-note-b", "byte-link-b", shared.ID, "shared.png", time.Now().UnixMilli())
	}))
	second, err := Prepare([]byte("remove-me"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("byte-note-a", "byte-link-c", second)
	detached := time.Now().Add(-48 * time.Hour).UnixMilli()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx,
			`UPDATE note_attachments SET detached_ms=? WHERE id IN ('byte-link-a','byte-link-c')`, detached)
		return updateErr
	}))

	result, err := s.store.Collect(s.ctx, time.Now().UnixMilli(), false)
	s.Require().NoError(err)
	s.Equal(2, result.Attachments)
	s.Equal(1, result.Objects)
	s.Equal(int64(len("remove-me")), result.Bytes)
	s.False(result.Deferred)

	other, err := Prepare([]byte("deferred"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("byte-note-a", "byte-link-d", other)
	release := s.data.SuspendBackground()
	deferred, err := s.store.Collect(s.ctx, time.Now().UnixMilli(), true)
	release()
	s.Require().NoError(err)
	s.True(deferred.Deferred)
	s.Zero(deferred.Attachments)
	s.Zero(deferred.Objects)
	s.Zero(deferred.Bytes)
}

func (s *mediaSuite) TestCollectPublishesZeroCountsAfterTransactionRollback() {
	s.addNote("rollback-note")
	prepared, err := Prepare([]byte("rollback payload"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("rollback-note", "rollback-link", prepared)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		if _, updateErr := tx.ExecContext(s.ctx,
			`UPDATE note_attachments SET detached_ms=? WHERE id='rollback-link'`,
			time.Now().Add(-48*time.Hour).UnixMilli()); updateErr != nil {
			return updateErr
		}
		_, triggerErr := tx.ExecContext(s.ctx, `CREATE TRIGGER fail_gc_delete BEFORE DELETE ON media_objects `+
			`BEGIN SELECT RAISE(ABORT,'collection failed'); END`)
		return triggerErr
	}))
	result, err := s.store.Collect(s.ctx, time.Now().UnixMilli(), false)
	s.Error(err)
	s.Equal(CollectionResult{}, result)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var links, objects int
		if queryErr := tx.QueryRowContext(s.ctx,
			`SELECT count(*) FROM note_attachments WHERE id='rollback-link'`).Scan(&links); queryErr != nil {
			return queryErr
		}
		if err := tx.QueryRowContext(s.ctx, `SELECT count(*) FROM media_objects`).Scan(&objects); err != nil {
			return err
		}
		s.Equal(1, links)
		s.Equal(1, objects)
		return nil
	}))
}
