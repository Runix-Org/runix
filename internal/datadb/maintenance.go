package datadb

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

var (
	ErrMaintenanceBusy        = errors.New("data maintenance is already active")
	ErrIncrementalUnsupported = errors.New("incremental vacuum is not enabled")
)

type Snapshot struct {
	At                                              time.Time
	MainBytes, WALBytes, SHMBytes                   int64
	PageSize, PageCount, FreePages                  int64
	MediaBytes, MediaCount, ActiveNotes, TrashNotes int64
	AutoVacuum                                      int
}

func (s Snapshot) ReusableBytes() int64 { return s.FreePages * s.PageSize }
func (s Snapshot) PhysicalBytes() int64 { return s.MainBytes + s.WALBytes }

type CompactionPlan struct {
	Snapshot                                  Snapshot
	DBFreeBytes, TempFreeBytes, RequiredBytes int64
}

type CompactionResult struct {
	Before, After Snapshot
	SavedBytes    int64
	NoGain        bool
}

func fileSize(path string, optional bool) (int64, error) {
	info, err := os.Stat(path)
	if optional && errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (s *Store) snapshot(ctx context.Context) (Snapshot, error) {
	var out Snapshot
	out.At = time.Now()
	for _, item := range []struct {
		pragma string
		target *int64
	}{
		{"page_size", &out.PageSize},
		{"page_count", &out.PageCount},
		{"freelist_count", &out.FreePages},
		{"auto_vacuum", nil},
	} {
		if item.target != nil {
			if err := s.db.QueryRowContext(ctx, "PRAGMA "+item.pragma).Scan(item.target); err != nil {
				return out, err
			}
		} else if err := s.db.QueryRowContext(ctx, "PRAGMA "+item.pragma).Scan(&out.AutoVacuum); err != nil {
			return out, err
		}
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*), coalesce(sum(size_bytes),0) FROM media_objects`,
	).Scan(&out.MediaCount, &out.MediaBytes); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM notes WHERE deleted_ms IS NULL`,
	).Scan(&out.ActiveNotes); err != nil {
		return out, err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM notes WHERE deleted_ms IS NOT NULL`,
	).Scan(&out.TrashNotes); err != nil {
		return out, err
	}
	var err error
	if out.MainBytes, err = fileSize(s.path, false); err != nil {
		return out, err
	}
	if out.WALBytes, err = fileSize(s.path+"-wal", true); err != nil {
		return out, err
	}
	if out.SHMBytes, err = fileSize(s.path+"-shm", true); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) Snapshot(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return Snapshot{}, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return Snapshot{}, ErrClosed
	}
	return s.snapshot(ctx)
}

func freeBytes(path string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, err
	}
	if stat.Bsize <= 0 {
		return 0, errors.New("filesystem block size must be positive")
	}
	if stat.Bavail > math.MaxInt64 {
		return 0, errors.New("filesystem free bytes exceed the supported range")
	}
	available := int64(stat.Bavail)
	if available > math.MaxInt64/stat.Bsize {
		return 0, errors.New("filesystem free bytes exceed the supported range")
	}
	return available * stat.Bsize, nil
}

// Match the embedded Unix VFS: use the first directory with write/search access.
// No code in this process changes SQLite's global sqlite3_temp_directory override.
func sqliteTempDir() (string, error) {
	for _, path := range []string{
		os.Getenv("SQLITE_TMPDIR"), os.Getenv("TMPDIR"),
		"/var/tmp", "/usr/tmp", "/tmp", ".",
	} {
		if path == "" {
			continue
		}
		// #nosec G703 -- Trusted process env mirrors SQLite VFS; metadata-only selection, no containment promise.
		info, err := os.Stat(path)
		if err == nil && info.IsDir() && syscall.Access(path, 3) == nil {
			return path, nil
		}
	}
	return "", errors.New("SQLite has no writable temporary directory")
}

func (s *Store) preflight(ctx context.Context) (CompactionPlan, error) {
	before, err := s.snapshot(ctx)
	if err != nil {
		return CompactionPlan{}, err
	}
	probe := s.freeSpace
	if probe == nil {
		probe = freeBytes
	}
	dbFree, err := probe(filepath.Dir(s.path))
	if err != nil {
		return CompactionPlan{}, err
	}
	tempDir, err := sqliteTempDir()
	if err != nil {
		return CompactionPlan{}, err
	}
	tempFree, err := probe(tempDir)
	if err != nil {
		return CompactionPlan{}, err
	}
	need := before.PhysicalBytes()
	logical := before.PageSize * before.PageCount
	if logical > need {
		need = logical
	}
	need *= 2
	return CompactionPlan{Snapshot: before, DBFreeBytes: dbFree, TempFreeBytes: tempFree, RequiredBytes: need}, nil
}

func (s *Store) Preflight(ctx context.Context) (CompactionPlan, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return CompactionPlan{}, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return CompactionPlan{}, ErrClosed
	}
	return s.preflight(ctx)
}

func (s *Store) BeginMaintenance() (func(), error) {
	s.maintenance.Lock()
	defer s.maintenance.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if s.maintained {
		return nil, ErrMaintenanceBusy
	}
	s.maintained = true
	var once sync.Once
	return func() { once.Do(func() { s.maintenance.Lock(); s.maintained = false; s.maintenance.Unlock() }) }, nil
}

func (s *Store) Compact(ctx context.Context) (result CompactionResult, returnErr error) {
	if err := s.acquire(ctx); err != nil {
		return CompactionResult{}, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return CompactionResult{}, ErrClosed
	}
	plan, err := s.preflight(ctx)
	if err != nil {
		return CompactionResult{}, err
	}
	if plan.DBFreeBytes < plan.RequiredBytes || plan.TempFreeBytes < plan.RequiredBytes {
		return CompactionResult{}, fmt.Errorf(
			"insufficient free space for compaction (need %d bytes)", plan.RequiredBytes)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return CompactionResult{}, err
	}
	connOpen := true
	defer func() {
		if connOpen {
			returnErr = errors.Join(returnErr, conn.Close())
		}
	}()
	var busy, logFrames, checkpointed int
	if err = conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(
		&busy, &logFrames, &checkpointed); err != nil {
		return CompactionResult{}, err
	}
	if busy != 0 {
		return CompactionResult{}, errors.New("WAL checkpoint is busy")
	}
	if plan.Snapshot.AutoVacuum != 2 {
		if _, err = conn.ExecContext(ctx, "PRAGMA auto_vacuum=INCREMENTAL"); err != nil {
			return CompactionResult{}, err
		}
	}
	if err = ctx.Err(); err != nil {
		return CompactionResult{}, err
	}
	vacuumCtx := context.WithoutCancel(ctx)
	if _, err = conn.ExecContext(vacuumCtx, "VACUUM"); err != nil {
		return CompactionResult{}, err
	}
	var mode int
	if err = conn.QueryRowContext(vacuumCtx, "PRAGMA auto_vacuum").Scan(&mode); err != nil {
		return CompactionResult{}, err
	}
	if mode != 2 {
		return CompactionResult{}, errors.New("SQLite did not enable incremental vacuum")
	}
	if err = conn.QueryRowContext(vacuumCtx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(
		&busy, &logFrames, &checkpointed); err != nil {
		return CompactionResult{}, err
	}
	if busy != 0 {
		return CompactionResult{}, errors.New("WAL checkpoint is busy after compaction")
	}
	if err = conn.Close(); err != nil {
		return CompactionResult{}, err
	}
	connOpen = false
	after, err := s.snapshot(vacuumCtx)
	if err != nil {
		return CompactionResult{}, err
	}
	saved := plan.Snapshot.PhysicalBytes() - after.PhysicalBytes()
	return CompactionResult{Before: plan.Snapshot, After: after, SavedBytes: saved, NoGain: saved <= 0}, nil
}

func (s *Store) SuspendBackground() func() {
	s.maintenance.Lock()
	s.backgroundSuspensions++
	s.maintenance.Unlock()
	var once sync.Once
	return func() { once.Do(func() { s.maintenance.Lock(); s.backgroundSuspensions--; s.maintenance.Unlock() }) }
}

func (s *Store) tryAcquire() error {
	select {
	case s.gate <- struct{}{}:
		if s.closed {
			<-s.gate
			return ErrClosed
		}
		return nil
	default:
		return ErrMaintenanceBusy
	}
}

func (s *Store) Incremental(ctx context.Context, pages int) (Snapshot, error) {
	if pages <= 0 || pages > 256 {
		return Snapshot{}, errors.New("incremental vacuum pages must be between 1 and 256")
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.tryAcquire(); err != nil {
		return Snapshot{}, err
	}
	defer func() { <-s.gate }()
	var mode int
	if err := s.db.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&mode); err != nil {
		return Snapshot{}, err
	}
	if mode != 2 {
		return Snapshot{}, ErrIncrementalUnsupported
	}
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf("PRAGMA incremental_vacuum(%d)", pages)); err != nil {
		return Snapshot{}, err
	}
	return s.snapshot(ctx)
}

func (s *Store) Optimize(ctx context.Context, initial bool) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.tryAcquire(); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	arg := ""
	if initial {
		arg = "=0x10002"
	}
	if _, err := s.db.ExecContext(ctx, "PRAGMA optimize"+arg); err != nil {
		return err
	}
	var busy, a, b int
	if err := s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &a, &b); err != nil {
		return err
	}
	return nil
}
