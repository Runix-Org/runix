package datamaintenance

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/media"
	"runix/internal/notes"
	"runix/internal/usage"
)

type coordinatorSuite struct {
	suite.Suite
	ctx         context.Context
	data        *datadb.Store
	resources   *media.Store
	notes       *notes.Store
	coordinator *Coordinator
	now         time.Time
}

func TestCoordinatorSuite(t *testing.T) { suite.Run(t, new(coordinatorSuite)) }

func (s *coordinatorSuite) SetupTest() {
	s.ctx = s.T().Context()
	var err error
	s.data, err = datadb.Open(s.ctx, datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	s.resources, err = media.Open(s.data)
	s.Require().NoError(err)
	s.notes, err = notes.Open(s.ctx, s.data, nil)
	s.Require().NoError(err)
	s.coordinator, err = Open(s.ctx, s.data, s.resources, Hooks{
		Ready: s.notes.Editors().MaintenanceReady, Quiesce: s.notes.Editors().Quiesce,
	})
	s.Require().NoError(err)
	s.now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.coordinator.now = func() time.Time { return s.now }
	s.coordinator.Activity()
}

func (s *coordinatorSuite) TearDownTest() {
	s.Require().NoError(s.notes.Editors().Shutdown(context.Background()))
	s.Require().NoError(s.data.Close(context.Background()))
}

func (s *coordinatorSuite) exec(query string, args ...any) {
	s.T().Helper()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.ctx, query, args...)
		return err
	}))
}

func (s *coordinatorSuite) garbage(count int) {
	s.T().Helper()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		for i := range count {
			payload := binary.LittleEndian.AppendUint64(nil, uint64(i))
			prepared, err := media.Prepare(payload, "png", 1, 1)
			if err != nil {
				return err
			}
			if _, err = s.resources.PutOrReuse(s.ctx, tx, prepared); err != nil {
				return err
			}
		}
		return nil
	}))
}

func (s *coordinatorSuite) snapshot() datadb.Snapshot {
	s.T().Helper()
	report, err := s.coordinator.Snapshot(s.ctx)
	s.Require().NoError(err)
	return report.Database
}

func (s *coordinatorSuite) TestFirstIdleIntervalAndOffPersistence() {
	s.garbage(2)
	s.now = s.now.Add(idleDelay - time.Nanosecond)
	ran, err := s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.False(ran)
	s.Equal(int64(2), s.snapshot().MediaCount)
	s.now = s.now.Add(time.Nanosecond)
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.True(ran)
	s.Equal(int64(0), s.snapshot().MediaCount)
	s.Equal(s.now, s.coordinator.Status().LastSuccess)
	s.garbage(1)
	s.now = s.now.Add(cycleInterval - time.Nanosecond)
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.False(ran)
	s.Require().NoError(s.coordinator.SetAutomatic(s.ctx, false))
	s.now = s.now.Add(time.Nanosecond)
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.False(ran)
	reopened, err := Open(s.ctx, s.data, s.resources, s.coordinator.hooks)
	s.Require().NoError(err)
	s.False(reopened.Automatic())
	s.Require().NoError(s.coordinator.SetAutomatic(s.ctx, true))
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.True(ran)
	s.Equal(int64(0), s.snapshot().MediaCount)
}

func (s *coordinatorSuite) TestBoundedCycleAndReturningActivityStopNewBatches() {
	s.garbage(300)
	s.now = s.now.Add(idleDelay)
	ran, err := s.coordinator.RunIdle(s.ctx)
	s.Require().NoError(err)
	s.True(ran)
	s.Equal(int64(300-maxBatches*media.GCObjectBatch), s.snapshot().MediaCount)
	// Trigger input immediately after the first GC batch of the next cycle.
	s.now = s.now.Add(cycleInterval)
	s.garbage(300)
	calls := 0
	s.coordinator.hooks.Ready = func() bool {
		calls++
		if calls == 3 {
			s.coordinator.Activity()
		}
		return true
	}
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.Require().NoError(err)
	s.True(ran)
	s.True(s.coordinator.Status().Deferred)
	s.Equal(int64(300-media.GCObjectBatch), s.snapshot().MediaCount)
}

func (s *coordinatorSuite) TestBusyAndCancelledWorkLeaveWritesAvailable() {
	s.garbage(1)
	s.now = s.now.Add(idleDelay)
	release, err := s.data.BeginMaintenance()
	s.Require().NoError(err)
	_, err = s.coordinator.Collect(s.ctx)
	s.ErrorIs(err, datadb.ErrMaintenanceBusy)
	_, err = s.coordinator.Compact(s.ctx)
	s.ErrorIs(err, datadb.ErrMaintenanceBusy)
	ran, err := s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.False(ran)
	release()
	resume := s.data.SuspendBackground()
	ran, err = s.coordinator.RunIdle(s.ctx)
	s.NoError(err)
	s.True(ran)
	s.True(s.coordinator.Status().Deferred)
	s.Equal(int64(1), s.snapshot().MediaCount)
	resume()
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	_, err = s.coordinator.Compact(ctx)
	s.ErrorIs(err, context.Canceled)
	s.False(s.coordinator.Status().Pending)
	s.exec("INSERT INTO settings(key,value) VALUES('after_cancel','true')")
	result, err := s.coordinator.Collect(s.ctx)
	s.Require().NoError(err)
	s.Equal(1, result.Objects)
	s.Equal(int64(8), result.Bytes)
}

func (s *coordinatorSuite) TestCompactionFlushesBeforeWriteGateAndResumesEditors() {
	session, err := s.notes.Editors().Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.Edit("# Preserved\n\nТекст"))
	plan, err := s.coordinator.Preflight(s.ctx)
	s.Require().NoError(err)
	s.Positive(plan.RequiredBytes)
	s.coordinator.hooks.Quiesce = func(ctx context.Context) (func(), error) {
		admitted, writeErr := s.data.BackgroundWrite(ctx, func(*sql.Tx) error {
			return errors.New("background work must not enter during flush")
		})
		s.NoError(writeErr)
		s.False(admitted)
		resume, quiesceErr := s.notes.Editors().Quiesce(ctx)
		if quiesceErr == nil {
			s.ErrorIs(session.Edit("blocked"), notes.ErrEditorPaused)
			s.True(s.coordinator.Status().Pending)
		}
		return resume, quiesceErr
	}
	result, err := s.coordinator.Compact(s.ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), result.After.ActiveNotes)
	stored, err := s.notes.Get(s.ctx, session.Snapshot().Note.ID)
	s.Require().NoError(err)
	s.Equal("# Preserved\n\nТекст", stored.Content)
	s.Require().NoError(session.Edit("editing resumed"))
	s.Require().NoError(session.Flush(s.ctx))
	s.False(s.coordinator.Status().Pending)
	s.exec("INSERT INTO settings(key,value) VALUES('after_compact','true')")
}

func (s *coordinatorSuite) TestFailedDirtyFlushBlocksCompactionWithoutLosingInput() {
	session, err := s.notes.Editors().Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.Edit("Keep unsaved source"))
	s.exec(`CREATE TRIGGER reject_note BEFORE INSERT ON notes BEGIN SELECT RAISE(ABORT,'save blocked'); END`)
	_, err = s.coordinator.Compact(s.ctx)
	s.Require().Error(err)
	s.Contains(err.Error(), "save blocked")
	s.Equal("Keep unsaved source", session.Snapshot().Content)
	s.Equal(notes.SaveError, session.Snapshot().State)
	s.False(s.coordinator.Status().Pending)
	s.True(s.coordinator.Status().LastSuccess.IsZero())
	s.Require().NoError(session.Edit("Retained and editable"))
	s.exec("DROP TRIGGER reject_note")
	s.Require().NoError(session.Flush(s.ctx))
	_, err = s.coordinator.Compact(s.ctx)
	s.NoError(err)
}

func (s *coordinatorSuite) TestGCFailureRetainsPreviousSuccessAndLogicalBytes() {
	s.garbage(1)
	result, err := s.coordinator.Collect(s.ctx)
	s.Require().NoError(err)
	s.Equal(int64(8), result.Bytes)
	success := s.coordinator.Status().LastSuccess
	s.now = s.now.Add(time.Second)
	s.garbage(2)
	s.exec(`CREATE TRIGGER reject_gc BEFORE DELETE ON media_objects BEGIN SELECT RAISE(ABORT,'GC blocked'); END`)
	result, err = s.coordinator.Collect(s.ctx)
	s.Require().Error(err)
	s.Equal(media.CollectionResult{}, result)
	s.Equal(int64(2), s.snapshot().MediaCount)
	s.Equal(success, s.coordinator.Status().LastSuccess)
	s.Contains(s.coordinator.Status().Error, "GC blocked")
	s.False(s.coordinator.Status().Pending)
	s.exec("DROP TRIGGER reject_gc")
}

func (s *coordinatorSuite) TestAutomaticOffDoesNotDisableRetention() {
	s.Require().NoError(s.coordinator.SetAutomatic(s.ctx, false))
	note, err := s.notes.Save(s.ctx, notes.Note{Content: "Expired trash"})
	s.Require().NoError(err)
	_, err = s.notes.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.exec("UPDATE notes SET deleted_ms=? WHERE id=?", time.Now().Add(-40*24*time.Hour).UnixMilli(), note.ID)
	state, err := usage.Open(s.ctx, usage.Environment{StateHome: filepath.Join(s.T().TempDir(), "state")})
	s.Require().NoError(err)
	defer func() { s.NoError(state.Close(context.Background())) }()
	removed, err := s.notes.RunRetention(s.ctx, state)
	s.Require().NoError(err)
	s.Equal(1, removed)
	s.Equal(int64(0), s.snapshot().TrashNotes)
	s.False(s.coordinator.Automatic())
}

func (s *coordinatorSuite) TestSettingFailureDoesNotPublishAndMalformedValueIsNotDefault() {
	s.exec(`CREATE TRIGGER reject_setting BEFORE INSERT ON settings
		WHEN NEW.key='storage.automatic_maintenance' BEGIN SELECT RAISE(ABORT,'setting blocked'); END`)
	s.Error(s.coordinator.SetAutomatic(s.ctx, false))
	s.True(s.coordinator.Automatic())
	s.exec("DROP TRIGGER reject_setting")
	s.exec("INSERT INTO settings(key,value) VALUES(?, '1')", automaticKey)
	_, err := Open(s.ctx, s.data, s.resources, s.coordinator.hooks)
	s.ErrorContains(err, "must be true or false")
}

func (s *coordinatorSuite) TestIncrementalThresholdRequiresModeBytesAndPageRatio() {
	for _, tc := range []struct {
		name        string
		mode        int
		pages, free int64
		eligible    bool
	}{
		{"both boundaries", 2, 128000, 25600, true},
		{"below bytes", 2, 100000, 25599, false},
		{"below ratio", 2, 128001, 25600, false},
		{"none", 0, 128000, 25600, false},
		{"full", 1, 128000, 25600, false},
	} {
		s.Run(tc.name, func() {
			s.Equal(tc.eligible, incrementalEligible(datadb.Snapshot{
				AutoVacuum: tc.mode, PageSize: 4096, PageCount: tc.pages, FreePages: tc.free,
			}))
		})
	}
}
