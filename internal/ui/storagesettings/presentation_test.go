package storagesettings

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/datamaintenance"
	"runix/internal/media"
)

type presentationSuite struct{ suite.Suite }

func TestPresentationSuite(t *testing.T) { suite.Run(t, new(presentationSuite)) }

func (s *presentationSuite) TestDiagnosticReportDoesNotInventMissingMeasurements() {
	value := state{Path: "Not available", Maintenance: "Idle", LastSuccess: "No successful maintenance this session"}
	report := diagnostics(value)
	s.Contains(report, "Storage statistics: Not available")
	s.NotContains(report, "Main file: 0 B")
	s.NotContains(report, "Auto-vacuum: NONE")
	s.Contains(report, "No successful maintenance this session")
}

func (s *presentationSuite) TestDiagnosticReportSeparatesPhysicalAndLogicalBytesAndRedactsHome() {
	home := s.T().TempDir()
	s.T().Setenv("HOME", home)
	path := filepath.Join(home, ".local", "share", "runix", "db.sqlite")
	value := state{
		Path: privatePath(path), StatsReady: true, StatsStale: true,
		Stats: datadb.Snapshot{
			At:        time.Date(2026, 12, 10, 4, 30, 0, 0, time.FixedZone("local", 3*3600)),
			MainBytes: 2048, WALBytes: 1024, SHMBytes: 1024, MediaBytes: 1024,
			PageSize: 1024, PageCount: 2, FreePages: 1, MediaCount: 1, ActiveNotes: 3, TrashNotes: 2,
			AutoVacuum: 2,
		},
		Error: privateText("could not read " + path), Maintenance: "Idle",
		LastSuccess: "No successful maintenance this session",
	}
	report := diagnostics(value)
	s.NotContains(report, home)
	s.Contains(report, "Database path: ~/.local/share/runix/db.sqlite")
	s.Contains(report, "Physical database size: 3.0 KiB")
	s.Contains(report, "SHM: 1.0 KiB")
	s.Contains(report, "Images (logical): 1.0 KiB")
	s.Contains(report, "Reusable space: 1.0 KiB")
	s.Contains(report, "Auto-vacuum: INCREMENTAL")
	s.Contains(report, "Snapshot is out of date.")
	s.Contains(report, "Active notes: 3")
	s.Contains(report, "Recently deleted notes: 2")
	s.Equal(filepath.Join(home+"-other", "db.sqlite"), privatePath(filepath.Join(home+"-other", "db.sqlite")))
}

func (s *presentationSuite) TestResultsNeverCallLogicalDeletionDiskSavings() {
	now := time.Now()
	result := datamaintenance.OptimizeResult{
		CleanupCompleted: true, Collection: media.CollectionResult{Bytes: 12 << 20},
		Before: datadb.Snapshot{At: now, MainBytes: 100 << 20},
		After:  datadb.Snapshot{At: now, MainBytes: 100 << 20, WALBytes: 1024},
	}
	message := optimizationMessage(result, nil)
	s.Contains(message, "Removed 12.0 MiB of unused images.")
	s.Contains(message, "Database size did not decrease.")
	s.NotContains(message, "saved")
	s.NotContains(message, "reduced by")
	result.CompactSkipped = "Compaction was cancelled."
	message = optimizationMessage(result, nil)
	s.Contains(message, "Images cleaned up. The database was not compacted.")
	s.Contains(message, "Compaction was cancelled.")
	s.NotContains(message, "Optimization complete.")
	s.NotContains(optimizationMessage(result, errors.New("read failed")), "Optimization complete.")
	result.After = datadb.Snapshot{}
	s.NotContains(optimizationMessage(result, nil), "Database size did not decrease.")
	result.CleanupCompleted = false
	s.Empty(optimizationMessage(result, nil))
}

func (s *presentationSuite) TestPhysicalReductionIncludesWriteLogButNotSharedMemory() {
	now := time.Now()
	before := datadb.Snapshot{At: now, MainBytes: 2048, WALBytes: 1024, SHMBytes: 4096}
	after := datadb.Snapshot{At: now, MainBytes: 2048, SHMBytes: 8192}
	s.Equal("Database size reduced by 1.0 KiB.", physicalResult(before, after))
}
