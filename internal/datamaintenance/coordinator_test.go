package datamaintenance

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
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

func (s *coordinatorSuite) garbagePayload(size int) {
	s.T().Helper()
	prepared, err := media.Prepare(make([]byte, size), "png", 1, 1)
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, err := s.resources.PutOrReuse(s.ctx, tx, prepared)
		return err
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

func (s *coordinatorSuite) TestCompactionPreservesDraftAndResumesEditors() {
	session, err := s.notes.Editors().Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Draft"))
	s.Require().NoError(session.Edit("# Preserved\n\nТекст"))
	plan, err := s.coordinator.Preflight(s.ctx)
	s.Require().NoError(err)
	s.Positive(plan.RequiredBytes)
	s.coordinator.hooks.Quiesce = func(ctx context.Context) (func(), error) {
		admitted, writeErr := s.data.BackgroundWrite(ctx, func(*sql.Tx) error {
			return errors.New("background work must not enter during compaction")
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
	s.Zero(result.After.ActiveNotes)
	_, err = s.notes.Get(s.ctx, session.Snapshot().Note.ID)
	s.ErrorIs(err, notes.ErrNotFound)
	s.Equal("# Preserved\n\nТекст", session.Snapshot().Content)
	s.Require().NoError(session.Edit("editing resumed"))
	s.Require().NoError(session.Flush(s.ctx))
	s.False(s.coordinator.Status().Pending)
	s.exec("INSERT INTO settings(key,value) VALUES('after_compact','true')")
}

func (s *coordinatorSuite) TestCompactionDoesNotRetryFailedSave() {
	session, err := s.notes.Editors().Open(s.ctx, "")
	s.Require().NoError(err)
	s.Require().NoError(session.EditTitle("Failed save"))
	s.Require().NoError(session.Edit("Keep unsaved source"))
	s.exec(`CREATE TRIGGER reject_note BEFORE INSERT ON notes BEGIN SELECT RAISE(ABORT,'save blocked'); END`)
	s.Require().ErrorContains(session.Flush(s.ctx), "save blocked")
	s.exec("DROP TRIGGER reject_note")
	_, err = s.coordinator.Compact(s.ctx)
	s.Require().NoError(err)
	s.Zero(s.snapshot().ActiveNotes)
	s.Equal("Keep unsaved source", session.Snapshot().Content)
	s.Equal(notes.SaveError, session.Snapshot().State)
	s.False(s.coordinator.Status().Pending)
	s.Require().NoError(session.Edit("Retained and editable"))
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
	note, err := s.notes.Save(s.ctx, notes.Note{Title: "Expired trash"})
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

func (s *coordinatorSuite) TestOptimizeThresholdBoundariesAndUnknownMetrics() {
	for _, tc := range []struct {
		name     string
		snapshot datadb.Snapshot
		want     bool
	}{
		{"one MiB and ten percent", datadb.Snapshot{PageSize: 4096, PageCount: 2560, FreePages: 256}, true},
		{"one page below ratio", datadb.Snapshot{PageSize: 4096, PageCount: 2560, FreePages: 255}, false},
		{"sixteen MiB threshold", datadb.Snapshot{PageSize: 4096, PageCount: 8192, FreePages: 4096}, true},
		{"absolute threshold with unknown page count", datadb.Snapshot{PageSize: 4096, FreePages: 4096}, true},
		{"missing page size", datadb.Snapshot{PageCount: 100, FreePages: 100}, false},
	} {
		s.Run(tc.name, func() { s.Equal(tc.want, shouldOfferCompact(tc.snapshot)) })
	}
}

func (s *coordinatorSuite) TestCompactPlanChangesRequireReconfirmation() {
	base := datadb.CompactionPlan{
		DBFreeBytes: 100, TempFreeBytes: 100, RequiredBytes: 50,
		Snapshot: datadb.Snapshot{MainBytes: 40},
	}
	s.True(compactPlanSafe(base))
	s.True(plansNoRiskier(base, base))
	needsMoreSpace := datadb.CompactionPlan{
		DBFreeBytes: 100, TempFreeBytes: 100, RequiredBytes: 51,
		Snapshot: datadb.Snapshot{MainBytes: 40},
	}
	s.False(plansNoRiskier(base, needsMoreSpace))
	lessAvailableButSafe := datadb.CompactionPlan{
		DBFreeBytes: 99, TempFreeBytes: 99, RequiredBytes: 50,
		Snapshot: datadb.Snapshot{MainBytes: 41},
	}
	s.True(compactPlanSafe(lessAvailableButSafe))
	s.True(plansNoRiskier(base, lessAvailableButSafe))
	newlyUnsafe := datadb.CompactionPlan{DBFreeBytes: 49, TempFreeBytes: 100, RequiredBytes: 50}
	s.False(compactPlanSafe(newlyUnsafe))
}

func (s *coordinatorSuite) TestOptimizeCancellationAndCleanupOnlySuccess() {
	s.garbage(2)
	subscribed, unsubscribe := s.coordinator.Subscribe()
	defer unsubscribe()
	_, err := s.coordinator.Optimize(s.ctx, OptimizeHooks{
		ConfirmCleanup: func(plan *datadb.CompactionPlan, unavailable error) (bool, error) {
			s.Nil(plan, "small database must not offer compaction")
			s.NoError(unavailable)
			return false, nil
		},
	})
	s.NoError(err)
	s.Equal(int64(2), s.snapshot().MediaCount)
	s.True(s.coordinator.Status().LastSuccess.IsZero(), "cancelled work is not a success")
	select {
	case <-subscribed:
	default:
		s.Fail("maintenance status change was not published")
	}
	result, err := s.coordinator.Optimize(s.ctx, OptimizeHooks{
		ConfirmCleanup: func(*datadb.CompactionPlan, error) (bool, error) { return true, nil },
	})
	s.Require().NoError(err)
	s.True(result.CleanupCompleted)
	s.Equal(int64(0), s.snapshot().MediaCount)
	s.Nil(result.Compaction)
	s.Empty(result.CompactSkipped)
	s.Positive(result.Before.MainBytes)
	s.Positive(result.After.MainBytes)
}

func (s *coordinatorSuite) TestOptimizeUsesPostCleanupThresholdAndCompacts() {
	const payloadSize = 2 << 20
	s.garbagePayload(payloadSize)
	compactConfirmations := 0
	result, err := s.coordinator.Optimize(s.ctx, OptimizeHooks{
		ConfirmCleanup: func(plan *datadb.CompactionPlan, unavailable error) (bool, error) {
			s.Nil(plan, "initially small storage must not offer compaction")
			s.NoError(unavailable)
			return true, nil
		},
		ConfirmCompact: func(plan datadb.CompactionPlan) (bool, error) {
			compactConfirmations++
			s.True(shouldOfferCompact(plan.Snapshot))
			s.True(compactPlanSafe(plan))
			return true, nil
		},
	})
	s.Require().NoError(err)
	s.True(result.CleanupCompleted)
	s.Equal(int64(payloadSize), result.Collection.Bytes)
	s.Equal(1, compactConfirmations, "fresh cleanup metrics require separate consent")
	s.NotNil(result.Compaction)
	s.Empty(result.CompactSkipped)
	s.Equal(int64(0), s.snapshot().MediaCount)
	s.False(s.coordinator.Status().Pending)
	s.Positive(result.Before.MainBytes)
	s.Positive(result.After.MainBytes)
}

func (s *coordinatorSuite) TestOptimizeDeclinesGrowthReconfirmationAfterResumingEditors() {
	s.garbagePayload(2 << 20)
	session, err := s.notes.Editors().Open(s.ctx, "")
	s.Require().NoError(err)
	baseQuiesce := s.notes.Editors().Quiesce
	confirmations := 0
	var confirmedRequired int64
	quiesces := 0
	s.coordinator.hooks.Quiesce = func(ctx context.Context) (func(), error) {
		resume, quiesceErr := baseQuiesce(ctx)
		if quiesceErr != nil {
			return resume, quiesceErr
		}
		quiesces++
		if quiesces <= 2 {
			largeValue := `"` + strings.Repeat("x", (3+quiesces*3)<<20) + `"`
			writeErr := s.data.Write(ctx, func(tx *sql.Tx) error {
				_, insertErr := tx.ExecContext(ctx,
					"INSERT INTO settings(key,value) VALUES('optimize_growth',?)", largeValue)
				return insertErr
			})
			if writeErr == nil {
				writeErr = s.data.Write(ctx, func(tx *sql.Tx) error {
					_, deleteErr := tx.ExecContext(ctx, "DELETE FROM settings WHERE key='optimize_growth'")
					return deleteErr
				})
			}
			if writeErr != nil {
				resume()
				return nil, writeErr
			}
			grownPlan, planErr := s.data.Preflight(ctx)
			s.Require().NoError(planErr)
			s.Greater(grownPlan.RequiredBytes, confirmedRequired)
			s.True(shouldOfferCompact(grownPlan.Snapshot))
		}
		return resume, nil
	}
	result, err := s.coordinator.Optimize(s.ctx, OptimizeHooks{
		ConfirmCleanup: func(*datadb.CompactionPlan, error) (bool, error) { return true, nil },
		ConfirmCompact: func(plan datadb.CompactionPlan) (bool, error) {
			confirmations++
			if confirmations > 1 {
				s.Require().NoError(session.EditTitle("Resumed"))
				s.Require().NoError(session.Edit("Editors resumed for confirmation"))
				s.Require().NoError(session.Flush(s.ctx))
			}
			if confirmations <= 2 {
				confirmedRequired = plan.RequiredBytes
				return true, nil
			}
			return false, nil
		},
	})
	s.Require().NoError(err)
	s.True(result.CleanupCompleted)
	s.True(result.Cancelled)
	s.Equal("compaction was not confirmed", result.CompactSkipped)
	s.Nil(result.Compaction)
	s.Equal(3, confirmations)
	s.Equal(int64(0), s.snapshot().MediaCount)
	s.False(s.coordinator.Status().Pending)
}

func (s *coordinatorSuite) TestOptimizeCollectionFailureKeepsPhysicalSnapshots() {
	s.garbage(1)
	s.exec(`CREATE TRIGGER reject_optimize_gc BEFORE DELETE ON media_objects
		BEGIN SELECT RAISE(ABORT,'Optimize GC blocked'); END`)
	result, err := s.coordinator.Optimize(s.ctx, OptimizeHooks{
		ConfirmCleanup: func(*datadb.CompactionPlan, error) (bool, error) { return true, nil },
	})
	s.Require().ErrorContains(err, "Optimize GC blocked")
	s.False(result.CleanupCompleted)
	s.Nil(result.Compaction)
	s.Positive(result.Before.MainBytes)
	s.Positive(result.After.MainBytes)
	s.Equal(int64(1), s.snapshot().MediaCount)
	s.False(s.coordinator.Status().Pending)
}
