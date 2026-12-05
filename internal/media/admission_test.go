package media

import (
	"database/sql"
	"time"
)

func (s *mediaSuite) TestStagingByteAndItemLimitsAreSharedAndReclaimable() {
	large, err := Prepare(make([]byte, MaxEncodedBytes), "png", 1, 1)
	s.Require().NoError(err)
	_, err = Prepare(make([]byte, MaxEncodedBytes+1), "png", 1, 1)
	s.ErrorIs(err, ErrInvalidPrepared)
	_, err = Prepare([]byte("x"), "png", MaxPixels, 2)
	s.ErrorIs(err, ErrInvalidPrepared)
	other, err := Open(s.data)
	s.Require().NoError(err)
	var staged []*Staged
	defer func() {
		for _, item := range staged {
			item.Release()
		}
	}()
	for range MaxStagedBytes / MaxEncodedBytes {
		item, stageErr := s.store.Stage(s.ctx, large)
		s.Require().NoError(stageErr)
		staged = append(staged, item)
	}
	_, err = other.Stage(s.ctx, large)
	s.ErrorIs(err, ErrStagingFull)
	for _, item := range staged {
		item.Release()
	}
	staged = nil
	small, err := Prepare([]byte("tiny"), "png", 1, 1)
	s.Require().NoError(err)
	for range MaxStagedItems {
		item, stageErr := other.Stage(s.ctx, small)
		s.Require().NoError(stageErr)
		staged = append(staged, item)
	}
	_, err = s.store.Stage(s.ctx, small)
	s.ErrorIs(err, ErrStagingFull)
	staged[0].Release()
	item, err := s.store.Stage(s.ctx, small)
	s.Require().NoError(err)
	staged = append(staged, item)
	s.ErrorIs(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, putErr := s.store.PutStaged(s.ctx, tx, staged[0])
		return putErr
	}), ErrReleased)
}

func (s *mediaSuite) TestMetadataPathsDoNotDependOnPayloadTable() {
	s.addNote("metadata-note")
	prepared, err := Prepare([]byte("metadata payload"), "png", 3, 5)
	s.Require().NoError(err)
	object := s.put("metadata-note", "metadata-attachment", prepared)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, dropErr := tx.ExecContext(s.ctx, `DROP TABLE media_blobs`)
		return dropErr
	}))
	metadata, err := s.store.Resolve(s.ctx, "metadata-note", "metadata-attachment")
	s.Require().NoError(err)
	s.Equal(object, metadata)
	listed, err := s.store.List(s.ctx, "metadata-note")
	s.Require().NoError(err)
	s.Equal([]Object{object}, listed)
	_, _, err = s.store.Read(s.ctx, "metadata-note", "metadata-attachment")
	s.Error(err)
	s.Zero(s.store.runtime.HoldCount, "a failed payload read must return its admission")
}

func (s *mediaSuite) TestReadHoldSurvivesOwnerPurgeUntilExplicitRelease() {
	s.addNote("reading-note")
	prepared, err := Prepare([]byte("original bytes"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("reading-note", "reading-attachment", prepared)
	payload, release, err := s.store.Read(s.ctx, "reading-note", "reading-attachment")
	s.Require().NoError(err)
	defer release()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, deleteErr := tx.ExecContext(s.ctx, `DELETE FROM notes WHERE id='reading-note'`)
		return deleteErr
	}))
	_, objects, err := s.store.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
	s.Require().NoError(err)
	s.Zero(objects)
	s.Equal([]byte("original bytes"), payload)
	release()
	_, objects, err = s.store.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
	s.Require().NoError(err)
	s.Equal(1, objects)
}

func (s *mediaSuite) TestOpeningAnotherBorrowerDoesNotRestartDetachedGrace() {
	s.addNote("expired-note")
	prepared, err := Prepare([]byte("expired bytes"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("expired-note", "expired-attachment", prepared)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx,
			`UPDATE note_attachments SET detached_ms=? WHERE id='expired-attachment'`,
			time.Now().Add(-48*time.Hour).UnixMilli())
		return updateErr
	}))
	borrower, err := Open(s.data)
	s.Require().NoError(err)
	links, objects, err := borrower.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
	s.Require().NoError(err)
	s.Equal(1, links)
	s.Equal(1, objects)
}

func (s *mediaSuite) TestTrashRetainsEvenExpiredDetachedRelationsUntilRestoreOrPurge() {
	s.addNote("trashed-note")
	prepared, err := Prepare([]byte("trash bytes"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("trashed-note", "trashed-attachment", prepared)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		if _, updateErr := tx.ExecContext(s.ctx,
			`UPDATE note_attachments SET detached_ms=? WHERE id='trashed-attachment'`,
			time.Now().Add(-48*time.Hour).UnixMilli()); updateErr != nil {
			return updateErr
		}
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=1 WHERE id='trashed-note'`)
		return updateErr
	}))
	links, objects, err := s.store.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
	s.Require().NoError(err)
	s.Zero(links)
	s.Zero(objects)
	metadata, err := s.store.Resolve(s.ctx, "trashed-note", "trashed-attachment")
	s.Require().NoError(err)
	s.Equal(int64(len("trash bytes")), metadata.SizeBytes)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=NULL WHERE id='trashed-note'`)
		return updateErr
	}))
	links, objects, err = s.store.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
	s.Require().NoError(err)
	s.Equal(1, links)
	s.Equal(1, objects)
}

func (s *mediaSuite) TestCollectorRejectsUnknownOwnersOfBlobsAndAttachmentRelations() {
	s.addNote("indirect-owner-note")
	prepared, err := Prepare([]byte("indirect owner bytes"), "png", 1, 1)
	s.Require().NoError(err)
	s.put("indirect-owner-note", "indirect-owner-attachment", prepared)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx,
			`UPDATE note_attachments SET detached_ms=? WHERE id='indirect-owner-attachment'`,
			time.Now().Add(-48*time.Hour).UnixMilli())
		return updateErr
	}))
	for _, target := range []struct{ name, create, insert string }{
		{
			"blob",
			`CREATE TABLE unexpected_indirect_owner(id TEXT REFERENCES media_blobs(media_id) ON DELETE CASCADE)`,
			`INSERT INTO unexpected_indirect_owner SELECT media_id FROM media_blobs`,
		},
		{
			"attachment",
			`CREATE TABLE unexpected_indirect_owner(id TEXT REFERENCES note_attachments(id) ON DELETE CASCADE)`,
			`INSERT INTO unexpected_indirect_owner SELECT id FROM note_attachments`,
		},
	} {
		s.Run(target.name, func() {
			s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
				if _, createErr := tx.ExecContext(s.ctx, target.create); createErr != nil {
					return createErr
				}
				_, insertErr := tx.ExecContext(s.ctx, target.insert)
				return insertErr
			}))
			defer func() {
				s.NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
					_, dropErr := tx.ExecContext(s.ctx, `DROP TABLE unexpected_indirect_owner`)
					return dropErr
				}))
			}()
			links, objects, collectErr := s.store.CollectUnused(s.ctx, time.Now().UnixMilli(), 1, 1)
			s.Error(collectErr)
			s.Zero(links)
			s.Zero(objects)
			s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
				var owners int
				if queryErr := tx.QueryRowContext(s.ctx,
					`SELECT count(*) FROM unexpected_indirect_owner`).Scan(&owners); queryErr != nil {
					return queryErr
				}
				s.Equal(1, owners, "GC must not cascade-delete an unregistered owner's data")
				return nil
			}))
		})
	}
}
