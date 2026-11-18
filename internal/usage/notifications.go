package usage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	"runix/internal/notifications"
)

const notificationBlock uint64 = 1 << 32

func processStart(stat []byte) (string, error) {
	// comm is parenthesized and may contain spaces and parentheses.
	end := strings.LastIndex(string(stat), ") ")
	if end < 0 {
		return "", errors.New("invalid process identity")
	}
	fields := strings.Fields(string(stat[end+2:]))
	if len(fields) <= 19 {
		return "", errors.New("missing process start time")
	}
	return fields[19], nil
}

func processOwner() (string, error) {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return "", err
	}
	start, err := processStart(stat)
	if err != nil {
		return "", err
	}
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s:%d:%s:%s", strings.TrimSpace(string(boot)), os.Getpid(), start,
		hex.EncodeToString(token[:])), nil
}

func ownerAlive(owner string) bool {
	parts := strings.Split(owner, ":")
	if len(parts) != 4 {
		return false
	}
	pid, err := strconv.Atoi(parts[1])
	if err != nil || pid <= 0 {
		return false
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return true // Uncertain ownership must not interrupt a possibly live operation.
	}
	if strings.TrimSpace(string(boot)) != parts[0] {
		return false
	}
	// #nosec G304 G703 -- pid is a validated positive integer, not an arbitrary path.
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	end := strings.LastIndex(string(stat), ") ")
	if end >= 0 && end+2 < len(stat) && (stat[end+2] == 'Z' || stat[end+2] == 'X') {
		return false
	}
	start, err := processStart(stat)
	return err != nil || start == parts[2]
}

func (s *Store) Reserve(ctx context.Context) (base uint64, err error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if acquireErr := s.acquire(ctx); acquireErr != nil {
		return 0, acquireErr
	}
	defer func() { <-s.gate }()
	if s.closed {
		return 0, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	var next int64
	err = tx.QueryRowContext(ctx, "SELECT value FROM notification_meta WHERE name='next_id'").Scan(&next)
	if errors.Is(err, sql.ErrNoRows) {
		next = 0
	} else if err != nil {
		return 0, err
	}
	if next < 0 || uint64(next) > math.MaxInt64-notificationBlock {
		return 0, errors.New("notification ID namespace overflow")
	}
	owner := s.owner
	if owner == "" {
		owner, err = processOwner()
		if err != nil {
			return 0, fmt.Errorf("identify notification owner: %w", err)
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO notification_owners(owner,active) VALUES(?,1)", owner)
		if err != nil {
			return 0, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO notification_meta(name,value) VALUES('next_id',?)
		ON CONFLICT(name) DO UPDATE SET value=excluded.value`, next+int64(notificationBlock))
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	s.owner = owner
	return uint64(next), nil
}

func validPersistentEntry(e notifications.PersistentEntry) bool {
	validSeverity := e.Severity == notifications.Info || e.Severity == notifications.Success ||
		e.Severity == notifications.Warning || e.Severity == notifications.Error || e.Severity == notifications.Progress
	validProgress := e.Progress == nil || (*e.Progress >= 0 && *e.Progress <= 1)
	return e.ID > 0 && e.ID <= math.MaxInt64 && e.Persistence == notifications.Persistent &&
		e.Count > 0 && !e.CreatedAt.IsZero() && !e.UpdatedAt.IsZero() && validSeverity && validProgress &&
		e.Duration >= 0 && (e.Severity == notifications.Progress) == e.CompletedAt.IsZero()
}

type storedNotification struct {
	entry notifications.PersistentEntry
	owner string
}

func loadNotifications(ctx context.Context, tx *sql.Tx) ([]storedNotification, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,owner,completed,completed_at,entry FROM notification_history")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedNotification
	for rows.Next() {
		var item storedNotification
		var id, completedAt int64
		var completed int
		var data string
		if err = rows.Scan(&id, &item.owner, &completed, &completedAt, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(data), &item.entry); err != nil {
			return nil, fmt.Errorf("invalid notification record: %w", err)
		}
		e := item.entry
		if id < 0 || !validPersistentEntry(e) || e.ID != uint64(id) ||
			completed != boolInt(e.Severity != notifications.Progress) ||
			(completed == 1 && completedAt != e.CompletedAt.UnixNano()) || (completed == 0 && completedAt != 0) {
			return nil, errors.New("invalid notification record")
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func loadOwners(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT owner,active FROM notification_owners")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]bool)
	for rows.Next() {
		var owner string
		var active int
		if err = rows.Scan(&owner, &active); err != nil {
			return nil, err
		}
		out[owner] = active == 1 && ownerAlive(owner)
	}
	return out, rows.Err()
}

func retentionValues(r notifications.Retention) (time.Time, time.Duration, int) {
	if r.Now.IsZero() {
		r.Now = time.Now()
	}
	if r.Age <= 0 {
		r.Age = 30 * 24 * time.Hour
	}
	if r.Limit <= 0 {
		r.Limit = 500
	}
	return r.Now, r.Age, r.Limit
}

func pruneNotifications(ctx context.Context, tx *sql.Tx, r notifications.Retention) error {
	now, age, limit := retentionValues(r)
	// Tombstones contain no content and remain until their writer can no longer submit stale updates.
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO notification_tombstones(id,owner)
		SELECT id,owner FROM notification_history WHERE completed=1 AND
		(completed_at <= ? OR id IN (SELECT id FROM notification_history WHERE completed=1
		ORDER BY completed_at DESC,id DESC LIMIT -1 OFFSET ?))`, now.Add(-age).UnixNano(), limit)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM notification_history
		WHERE id IN (SELECT id FROM notification_tombstones)`)
	return err
}

func (s *Store) LoadNotifications(ctx context.Context, retention notifications.Retention) (
	entries []notifications.PersistentEntry, err error,
) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if acquireErr := s.acquire(ctx); acquireErr != nil {
		return nil, acquireErr
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	owners, err := loadOwners(ctx, tx)
	if err != nil {
		return nil, err
	}
	all, err := loadNotifications(ctx, tx)
	if err != nil {
		return nil, err
	}
	now, _, _ := retentionValues(retention)
	for _, item := range all {
		live, known := owners[item.owner]
		if !known {
			return nil, errors.New("notification record has an unknown owner")
		}
		if item.entry.Severity != notifications.Progress || live {
			continue
		}
		e := item.entry
		e.Severity, e.Progress = notifications.Info, nil
		e.Message = strings.TrimSpace(e.Message + " (Interrupted)")
		e.CompletedAt, e.UpdatedAt = now, now
		if err = writeNotification(ctx, tx, e, s.owner); err != nil {
			return nil, err
		}
	}
	if err = pruneNotifications(ctx, tx, retention); err != nil {
		return nil, err
	}
	for owner, live := range owners {
		if live {
			continue
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM notification_tombstones WHERE owner=?", owner); err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM notification_owners WHERE owner=?
			AND NOT EXISTS(SELECT 1 FROM notification_history WHERE owner=?)`, owner, owner); err != nil {
			return nil, err
		}
	}
	retained, err := loadNotifications(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]notifications.PersistentEntry, 0, len(retained))
	for _, item := range retained {
		out = append(out, item.entry)
	}
	return out, nil
}

func writeNotification(ctx context.Context, tx *sql.Tx, e notifications.PersistentEntry, owner string) error {
	if !validPersistentEntry(e) {
		return errors.New("invalid persistent notification entry")
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	completed := e.Severity != notifications.Progress
	var stamp int64
	if completed {
		stamp = e.CompletedAt.UnixNano()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO notification_history(id,owner,completed,completed_at,entry)
		SELECT ?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM notification_tombstones WHERE id=?)
		ON CONFLICT(id) DO UPDATE SET completed=excluded.completed,
		completed_at=excluded.completed_at,entry=excluded.entry`,
		e.ID, owner, boolInt(completed), stamp, string(data), e.ID)
	return err
}

func (s *Store) Apply(
	ctx context.Context, mutation notifications.Mutation, retention notifications.Retention,
) (err error) {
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
		return err
	}
	defer func() {
		if err != nil {
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	if mutation.Clear {
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO notification_tombstones(id,owner)
			SELECT id,owner FROM notification_history`)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM notification_history"); err != nil {
			return err
		}
	}
	for _, id := range mutation.Delete {
		if id == 0 || id > math.MaxInt64 {
			return errors.New("invalid notification ID")
		}
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO notification_tombstones(id,owner)
			VALUES(?,coalesce((SELECT owner FROM notification_history WHERE id=?),?))`, id, id, s.owner)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM notification_history WHERE id=?", id); err != nil {
			return err
		}
	}
	terminal := false
	for _, e := range mutation.Upserts {
		if err = writeNotification(ctx, tx, e, s.owner); err != nil {
			return err
		}
		terminal = terminal || e.Severity != notifications.Progress
	}
	if terminal {
		if err = pruneNotifications(ctx, tx, retention); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
