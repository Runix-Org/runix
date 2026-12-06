package datadb

import (
	"context"
	"database/sql"
	"os"
)

func (s *storeSuite) TestIncrementalVacuumReclaimsOnlyRequestedPages() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	s.Require().NoError(store.Write(s.T().Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.T().Context(), `CREATE TABLE garbage(payload BLOB);
			INSERT INTO garbage VALUES(zeroblob(2097152)); DELETE FROM garbage`)
		return err
	}))
	before, err := store.Snapshot(s.T().Context())
	s.Require().NoError(err)
	s.Greater(before.FreePages, int64(32))
	after, err := store.Incremental(s.T().Context(), 32)
	s.Require().NoError(err)
	s.Greater(before.FreePages-after.FreePages, int64(0))
	s.LessOrEqual(before.FreePages-after.FreePages, int64(32))
	s.Less(after.PageCount, before.PageCount)
	s.T().Logf("incremental vacuum: free pages %d -> %d; pages %d -> %d",
		before.FreePages, after.FreePages, before.PageCount, after.PageCount)
}

func (s *storeSuite) TestNoneModeRequiresConfirmedFullCompaction() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	_, err := store.db.ExecContext(s.T().Context(), "PRAGMA auto_vacuum=NONE; VACUUM")
	s.Require().NoError(err)
	_, err = store.Incremental(s.T().Context(), 1)
	s.ErrorIs(err, ErrIncrementalUnsupported)
	mode, err := store.Snapshot(s.T().Context())
	s.Require().NoError(err)
	s.Equal(0, mode.AutoVacuum)
}

func (s *storeSuite) TestSnapshotDoesNotReadMediaPayloads() {
	store := s.open()
	defer func() { s.NoError(store.Close(context.Background())) }()
	s.Require().NoError(store.Write(s.T().Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.T().Context(), `INSERT INTO media_objects
			(id,sha256,format,width,height,size_bytes,created_ms)
			VALUES('metadata',zeroblob(32),'png',1,1,123,1); DROP TABLE media_blobs`)
		return err
	}))
	snapshot, err := store.Snapshot(s.T().Context())
	s.Require().NoError(err)
	s.Equal(int64(1), snapshot.MediaCount)
	s.Equal(int64(123), snapshot.MediaBytes)
}

func (s *storeSuite) TestTempDirectoryRejectsInvalidEnvironmentCandidate() {
	candidate := s.T().TempDir()
	s.T().Setenv("SQLITE_TMPDIR", candidate+"/missing")
	s.T().Setenv("TMPDIR", candidate)
	selected, err := sqliteTempDir()
	s.NoError(err)
	s.Equal(candidate, selected)
}

func (s *storeSuite) TestOnlyOptionalMissingSidecarsReportZero() {
	missing := s.T().TempDir() + "/missing"
	_, err := fileSize(missing, false)
	s.ErrorIs(err, os.ErrNotExist)
	bytes, err := fileSize(missing, true)
	s.NoError(err)
	s.Zero(bytes)
}
