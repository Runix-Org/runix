// Package usage stores launch counts, window state and browser preference without Qt or product lifecycle dependencies.
package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"runix/internal/frecency"
	"runix/internal/launchable"

	_ "modernc.org/sqlite" // Register the pure-Go database/sql driver.
)

const operationTimeout = 2 * time.Second

var (
	ErrClosed   = errors.New("usage store is closed")
	ErrOverflow = errors.New("launch count reached the integer limit")
)

// Environment is an explicit snapshot of the two state-path inputs. No process environment is read here.
type Environment struct{ StateHome, Home string }

// Path ignores unset, empty, or relative XDG_STATE_HOME, as required by XDG.
func (e Environment) Path() (string, error) {
	base := e.StateHome
	if !filepath.IsAbs(base) {
		if !filepath.IsAbs(e.Home) {
			return "", errors.New("history needs an absolute XDG_STATE_HOME or HOME path")
		}
		base = filepath.Join(e.Home, ".local", "state")
	}
	return filepath.Join(base, "runix", "db.sqlite"), nil
}

// Store serializes all operations, including Close. Load returns a caller-owned snapshot.
// Every operation has a two-second ceiling, or the caller's earlier cancellation/deadline.
// SQLite lock waits are limited to one second; failed or ambiguous writes are never retried.
type Store struct {
	db     *sql.DB
	gate   chan struct{}
	closed bool
	owner  string
}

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
	if err = prepareFile(path); err != nil {
		return nil, fmt.Errorf("prepare history database %q: %w", path, err)
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{"mode": {"rw"}, "_busy_timeout": {"1000"}, "_txlock": {"immediate"}}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("open history database %q: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err = initialize(ctx, db); err != nil {
		return nil, fmt.Errorf("initialize history database %q: %w", path, errors.Join(err, db.Close()))
	}
	store := &Store{db: db, gate: make(chan struct{}, 1)}
	return store, nil
}

func prepareFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// #nosec G304 G703 -- Explicit caller path; reject final symlinks and inspect without blocking on FIFOs.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	info, statErr := f.Stat()
	closeErr := f.Close()
	if statErr != nil {
		return errors.Join(statErr, closeErr)
	}
	if !info.Mode().IsRegular() {
		return errors.Join(errors.New("history database must be a regular file, not a link or device"), closeErr)
	}
	return closeErr
}

func validIdentity(id launchable.Identity) bool {
	return id.ProviderID != "" && id.ItemID != ""
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func load(ctx context.Context, q queryer) (map[launchable.Identity]Statistics, error) {
	return loadUsage(ctx, q, true)
}

func loadLegacy(ctx context.Context, q queryer) (map[launchable.Identity]Statistics, error) {
	return loadUsage(ctx, q, false)
}

func loadUsage(ctx context.Context, q queryer, dated bool) (statistics map[launchable.Identity]Statistics, err error) {
	stampColumn := "NULL"
	if dated {
		stampColumn = "last_success_ms"
	}
	rows, err := q.QueryContext(ctx, `SELECT provider_id, item_id, launch_count, `+stampColumn+`,
		typeof(provider_id), typeof(item_id), typeof(launch_count), typeof(`+stampColumn+`) FROM launch_usage`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	statistics = make(map[launchable.Identity]Statistics)
	for rows.Next() {
		var id launchable.Identity
		var value Statistics
		var providerType, itemType, countType, stampType string
		if err = rows.Scan(&id.ProviderID, &id.ItemID, &value.Count, &value.LastSuccess,
			&providerType, &itemType, &countType, &stampType); err != nil {
			return nil, err
		}
		if providerType != "text" || itemType != "text" || countType != "integer" ||
			value.Count <= 0 || !validIdentity(id) ||
			(stampType != "integer" && stampType != "null") {
			return nil, errors.New("history contains an invalid identity, launch count, or last-success timestamp")
		}
		if _, exists := statistics[id]; exists {
			return nil, errors.New("history contains duplicate identities")
		}
		statistics[id] = value
	}
	return statistics, rows.Err()
}

func loadV9(ctx context.Context, q queryer) (statistics map[launchable.Identity]Statistics, err error) {
	rows, err := q.QueryContext(ctx, `SELECT provider_id,item_id,launch_count,last_success_ms,
		frecency_score,frecency_reference_ms,typeof(provider_id),typeof(item_id),typeof(launch_count),
		typeof(last_success_ms),typeof(frecency_score),typeof(frecency_reference_ms) FROM launch_usage`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	statistics = make(map[launchable.Identity]Statistics)
	for rows.Next() {
		var id launchable.Identity
		var value Statistics
		var providerType, itemType, countType, stampType, scoreType, referenceType string
		if err = rows.Scan(&id.ProviderID, &id.ItemID, &value.Count, &value.LastSuccess,
			&value.Frecency.Score, &value.Frecency.ReferenceMS, &providerType, &itemType, &countType,
			&stampType, &scoreType, &referenceType); err != nil {
			return nil, err
		}
		if providerType != "text" || itemType != "text" || countType != "integer" ||
			!validIdentity(id) || value.Count < 0 || (stampType != "integer" && stampType != "null") ||
			scoreType != "real" || referenceType != "integer" || value.Frecency.Score < 0 ||
			math.IsNaN(value.Frecency.Score) || math.IsInf(value.Frecency.Score, 0) ||
			(value.Count == 0 && (value.LastSuccess.Valid || value.Frecency.Score != 0 ||
				value.Frecency.ReferenceMS != 0)) {
			return nil, errors.New("history contains an invalid usage or frecency value")
		}
		if _, exists := statistics[id]; exists {
			return nil, errors.New("history contains duplicate identities")
		}
		statistics[id] = value
	}
	return statistics, rows.Err()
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

func (s *Store) Load(ctx context.Context) (map[launchable.Identity]Statistics, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	values, err := loadV9(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("load history: %w", err)
	}
	return values, nil
}

func (s *Store) Increment(ctx context.Context, event SuccessEvent) (err error) {
	id := event.Identity
	if !validIdentity(id) {
		return errors.New("history needs a valid provider and a nonempty item ID")
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if acquireErr := s.acquire(ctx); acquireErr != nil {
		return acquireErr
	}
	defer func() { <-s.gate }()
	if s.closed {
		return ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin history increment: %w", err)
	}
	defer func() {
		if err != nil {
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	var count int64
	var stamp sql.NullInt64
	var current frecency.Value
	err = tx.QueryRowContext(ctx, `SELECT launch_count,last_success_ms,frecency_score,frecency_reference_ms
		FROM launch_usage WHERE provider_id=? AND item_id=?`, id.ProviderID, id.ItemID).
		Scan(&count, &stamp, &current.Score, &current.ReferenceMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return fmt.Errorf("read history increment state: %w", err)
	}
	if count == math.MaxInt64 {
		return ErrOverflow
	}
	next := current
	if !event.SkipRanking {
		if count == 0 {
			next = frecency.Value{Score: 1, ReferenceMS: event.UnixMS}
		} else {
			next = frecency.Add(current, event.UnixMS)
		}
	}
	if math.IsInf(next.Score, 0) || math.IsNaN(next.Score) {
		return errors.New("history frecency is not finite")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO launch_usage
		(provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms)
		VALUES(?,?,?,?,?,?) ON CONFLICT(provider_id,item_id) DO UPDATE SET
		launch_count=excluded.launch_count,last_success_ms=excluded.last_success_ms,
		frecency_score=excluded.frecency_score,frecency_reference_ms=excluded.frecency_reference_ms`,
		id.ProviderID, id.ItemID, count+1, maxStamp(stamp, event.UnixMS), next.Score, next.ReferenceMS)
	if err != nil {
		return fmt.Errorf("increment history: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit history increment: %w", err)
	}
	return nil
}

func maxStamp(previous sql.NullInt64, eventMS int64) sql.NullInt64 {
	if previous.Valid && previous.Int64 > eventMS {
		return previous
	}
	return sql.NullInt64{Int64: eventMS, Valid: true}
}

// Close waits for the current operation, then closes the database. A canceled
// wait leaves the store open so its owner can finish shutdown explicitly.
func (s *Store) Close(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil
	}
	var ownerErr error
	if s.owner != "" {
		_, ownerErr = s.db.ExecContext(ctx, "UPDATE notification_owners SET active=0 WHERE owner=?", s.owner)
	}
	s.closed = true
	return errors.Join(ownerErr, s.db.Close())
}
