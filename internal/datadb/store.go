// Package datadb owns the shared user-content database independently of STATE and Qt.
package datadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "modernc.org/sqlite" // Register the pure-Go SQLite driver.
)

const operationTimeout = 2 * time.Second

var ErrClosed = errors.New("data storage is closed")

// Environment is an explicit snapshot; relative XDG paths use an absolute HOME fallback.
type Environment struct{ DataHome, Home string }

func (e Environment) Path() (string, error) {
	base := e.DataHome
	if !filepath.IsAbs(base) {
		if !filepath.IsAbs(e.Home) {
			return "", errors.New("data storage needs an absolute XDG_DATA_HOME or HOME path")
		}
		base = filepath.Join(e.Home, ".local", "share")
	}
	return filepath.Join(base, "runix", "db.sqlite"), nil
}

// MediaRuntime is in-process admission shared by every Media borrower of this owner.
type MediaRuntime struct {
	Mu              sync.Mutex
	StagedBytes     int64
	Staged          map[string]struct{}
	Holds           map[string]int
	HoldCount       int
	NoteHolds       map[string]int
	NoteReleaseGate chan struct{}
	Recovered       bool
}

func NewMediaRuntime() *MediaRuntime {
	return &MediaRuntime{
		Staged:          make(map[string]struct{}),
		Holds:           make(map[string]int),
		NoteHolds:       make(map[string]int),
		NoteReleaseGate: make(chan struct{}, 1),
	}
}

// MediaAdmission returns owner-scoped state; it is never shared across DATA owners.
func (s *Store) MediaAdmission() *MediaRuntime { return s.media }

// Store owns physical connections and admission. Callbacks must not reenter this owner.
// Maintenance flushes domain workers BEFORE acquiring ordinary admission.
// Borrowers must join their workers before the owner closes.
type Store struct {
	db                    *sql.DB
	gate                  chan struct{}
	closed                bool
	path                  string
	media                 *MediaRuntime
	maintenance           sync.Mutex
	maintained            bool
	backgroundSuspensions int
	freeSpace             func(string) (int64, error)
}

// FilePath returns the file backing this owner for coordinated maintenance.
func (s *Store) FilePath() string { return s.path }

func Open(ctx context.Context, env Environment) (*Store, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := env.Path()
	if err != nil {
		return nil, err
	}
	db, err := openFile(path, true)
	if err != nil {
		return nil, fmt.Errorf("open data storage: %w", err)
	}
	store := &Store{db: db, gate: make(chan struct{}, 1), path: path, media: NewMediaRuntime()}
	if err = initialize(ctx, db); err == nil {
		err = configure(ctx, db)
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("prepare data storage: %w", err), db.Close())
	}
	return store, nil
}

func openFile(path string, create bool) (*sql.DB, error) {
	if create {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}
	flags := os.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if create {
		flags |= os.O_CREATE
	}
	// #nosec G304 G703 -- Explicit XDG path; refuse final symlinks, devices and FIFOs.
	file, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil, err
	}
	info, statErr := file.Stat()
	closeErr := file.Close()
	if statErr != nil || closeErr != nil {
		return nil, errors.Join(statErr, closeErr)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o222 == 0 {
		return nil, errors.New("database must be a writable regular file")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		entry, entryErr := os.Lstat(path + suffix)
		if entryErr != nil && !errors.Is(entryErr, os.ErrNotExist) {
			return nil, entryErr
		}
		if entryErr == nil && !entry.Mode().IsRegular() {
			return nil, errors.New("database sidecar must be a regular file, not a link")
		}
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{
		"mode": {"rw"}, "_txlock": {"immediate"},
		"_pragma": {"foreign_keys(1)", "busy_timeout(1000)", "synchronous(FULL)"},
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func configure(ctx context.Context, db *sql.DB) error {
	var version string
	if err := db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&version); err != nil {
		return err
	}
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return errors.New("cannot verify the SQLite WAL correction")
	}
	major, majorErr := strconv.Atoi(parts[0])
	minor, minorErr := strconv.Atoi(parts[1])
	patch, patchErr := strconv.Atoi(parts[2])
	walCorrected := major > 3 || major == 3 && (minor > 51 || minor == 51 && patch >= 3 ||
		minor == 50 && patch >= 7 || minor == 44 && patch >= 6)
	if errors.Join(majorErr, minorErr, patchErr) != nil || !walCorrected {
		return fmt.Errorf("SQLite %s does not have a verified WAL correction", version)
	}
	var journal string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journal); err != nil {
		return err
	}
	if journal != "wal" {
		return errors.New("data storage could not enable WAL")
	}
	for _, setting := range []struct {
		name     string
		expected int
	}{
		{"foreign_keys", 1}, {"busy_timeout", 1000}, {"synchronous", 2},
	} {
		var value int
		if err := db.QueryRowContext(ctx, "PRAGMA "+setting.name).Scan(&value); err != nil {
			return err
		}
		if value != setting.expected {
			return fmt.Errorf("data storage could not set %s", setting.name)
		}
	}
	return nil
}

func (s *Store) acquire(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s.gate
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Read provides a bounded, coherent transaction. Do not retain the transaction or its rows.
// Reads currently share single-connection admission with writes.
func (s *Store) Read(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.transaction(ctx, fn)
}

// BackgroundWrite skips work when another DATA operation owns admission.
// It is intended for bounded maintenance batches; callers can retry later.
func (s *Store) BackgroundWrite(ctx context.Context, fn func(*sql.Tx) error) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	s.maintenance.Lock()
	suspended := s.backgroundSuspensions > 0
	s.maintenance.Unlock()
	if suspended {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	select {
	case s.gate <- struct{}{}:
	default:
		return false, nil
	}
	defer func() { <-s.gate }()
	s.maintenance.Lock()
	suspended = s.backgroundSuspensions > 0
	s.maintenance.Unlock()
	if suspended {
		return false, nil
	}
	if s.closed {
		return false, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return true, err
	}
	return true, tx.Commit()
}

// Write commits only after the callback succeeds. Failed/ambiguous commits are never replayed.
func (s *Store) Write(ctx context.Context, fn func(*sql.Tx) error) error {
	return s.transaction(ctx, fn)
}

func (s *Store) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Close(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	s.maintenance.Lock()
	if s.closed {
		s.maintenance.Unlock()
		return nil
	}
	s.closed = true
	s.maintenance.Unlock()
	return s.db.Close()
}
