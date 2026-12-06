// Package datamaintenance coordinates DATA maintenance independently of Qt and STATE.
package datamaintenance

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"runix/internal/datadb"
	"runix/internal/media"
)

const (
	automaticKey         = "storage.automatic_maintenance"
	idleDelay            = 30 * time.Second
	cycleInterval        = 15 * time.Minute
	cycleBudget          = 100 * time.Millisecond
	maxBatches           = 4
	incrementalPages     = 256
	minimumReusableBytes = 100 << 20
)

// Hooks belong to the live domain owners, not the database. Quiesce must stop new
// edits/preparation and flush existing work WITHOUT taking DATA admission. Its
// release restores admission after maintenance, including after a failed flush.
// A host with more editors must compose all of them here before offering Compact.
type Hooks struct {
	Ready   func() bool
	Quiesce func(context.Context) (func(), error)
}

// Status is an immutable observation. LastSuccess is not changed by a failed or
// deferred operation. Error reports a failure, never an apparent empty database.
type Status struct {
	Operation   string
	Pending     bool
	Deferred    bool
	LastSuccess time.Time
	Error       string
}

// Report keeps dated approximate database statistics separate from operation state.
type Report struct {
	Database datadb.Snapshot
	Status   Status
}

// Coordinator borrows DATA/Media and owns no extra connection or independent timer.
// The product runs Run once, then cancels and joins it before closing domain owners.
type Coordinator struct {
	data      *datadb.Store
	media     *media.Store
	hooks     Hooks
	mu        sync.Mutex
	settingMu sync.Mutex
	automatic bool
	activity  time.Time
	lastCycle time.Time
	optimized bool
	status    Status
	now       func() time.Time
}

func Open(ctx context.Context, data *datadb.Store, resources *media.Store, hooks Hooks) (*Coordinator, error) {
	if data == nil || resources == nil || hooks.Ready == nil || hooks.Quiesce == nil {
		return nil, errors.New("data maintenance needs storage and editor admission")
	}
	c := &Coordinator{data: data, media: resources, hooks: hooks, automatic: true, now: time.Now}
	c.activity = c.now()
	err := data.Read(ctx, func(tx *sql.Tx) error {
		var value string
		err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", automaticKey).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		switch value {
		case "true":
			c.automatic = true
		case "false":
			c.automatic = false
		default:
			return errors.New("automatic maintenance setting must be true or false")
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load automatic maintenance: %w", err)
	}
	return c, nil
}

func (c *Coordinator) Automatic() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.automatic
}

// SetAutomatic publishes only a committed value. Off stops new scheduled batches,
// not an admitted short batch, Notes retention, foreign keys or WAL checkpoints.
func (c *Coordinator) SetAutomatic(ctx context.Context, enabled bool) error {
	c.settingMu.Lock()
	defer c.settingMu.Unlock()
	value := "false"
	if enabled {
		value = "true"
	}
	if err := c.data.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, automaticKey, value)
		return err
	}); err != nil {
		return err
	}
	c.mu.Lock()
	c.automatic = enabled
	c.mu.Unlock()
	return nil
}

// Activity records application-local input, not global desktop activity.
func (c *Coordinator) Activity() {
	c.mu.Lock()
	c.activity = c.now()
	c.mu.Unlock()
}

func (c *Coordinator) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func (c *Coordinator) Snapshot(ctx context.Context) (Report, error) {
	snapshot, err := c.data.Snapshot(ctx)
	return Report{Database: snapshot, Status: c.Status()}, err
}

func (c *Coordinator) Preflight(ctx context.Context) (datadb.CompactionPlan, error) {
	return c.data.Preflight(ctx)
}

func (c *Coordinator) begin(operation string) (func(), error) {
	release, err := c.data.BeginMaintenance()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.status.Pending = true
	c.status.Operation = operation
	c.status.Deferred = false
	c.status.Error = ""
	c.mu.Unlock()
	return release, nil
}

func (c *Coordinator) finish(err error, deferred bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.Pending = false
	c.status.Deferred = deferred
	if err != nil {
		c.status.Error = err.Error()
	} else if !deferred {
		c.status.LastSuccess = c.now()
	}
}

// Collect removes a single bounded batch of unused Media, never trash. Bytes are
// logical encoded bytes actually deleted, not a physical file-size reduction.
func (c *Coordinator) Collect(ctx context.Context) (result media.CollectionResult, err error) {
	release, err := c.begin("collect")
	if err != nil {
		return result, err
	}
	defer release()
	defer func() { c.finish(err, result.Deferred) }()
	return c.media.Collect(ctx, c.now().UTC().UnixMilli(), false)
}

// Compact must be called off the UI thread after the host confirms Preflight's
// space facts and temporary DATA unavailability. Waiting can be cancelled; a
// started VACUUM is allowed to finish, not advertised as safely cancellable.
func (c *Coordinator) Compact(ctx context.Context) (result datadb.CompactionResult, err error) {
	release, err := c.begin("compact")
	if err != nil {
		return result, err
	}
	defer release()
	defer func() { c.finish(err, false) }()
	resumeBackground := c.data.SuspendBackground()
	defer resumeBackground()
	resume, err := c.hooks.Quiesce(ctx)
	if err != nil {
		return result, err
	}
	defer resume()
	// Store.Compact acquires ordinary admission only after every flush has won.
	return c.data.Compact(ctx)
}

func (c *Coordinator) idle(now time.Time, interval bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.automatic && now.Sub(c.activity) >= idleDelay &&
		(!interval || c.lastCycle.IsZero() || now.Sub(c.lastCycle) >= cycleInterval)
}

func incrementalEligible(snapshot datadb.Snapshot) bool {
	return snapshot.AutoVacuum == 2 && snapshot.ReusableBytes() >= minimumReusableBytes &&
		snapshot.PageCount > 0 && snapshot.FreePages >= (snapshot.PageCount+4)/5
}

func maintenanceBusy(err error) bool {
	if errors.Is(err, datadb.ErrMaintenanceBusy) {
		return true
	}
	var coded interface{ Code() int }
	return errors.As(err, &coded) && (coded.Code()&255 == 5 || coded.Code()&255 == 6)
}

// RunIdle is one bounded cycle. The caller supplies time through normal clock
// progression; tests replace now, not a sleep or a production retry framework.
// BUSY is a deferral and never triggers a dense retry or replay of a commit.
func (c *Coordinator) RunIdle(ctx context.Context) (ran bool, err error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if !c.idle(c.now(), true) || !c.hooks.Ready() {
		return false, nil
	}
	release, err := c.begin("idle")
	if maintenanceBusy(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer release()
	started := c.now()
	c.mu.Lock()
	c.lastCycle = started
	c.mu.Unlock()
	deferred := false
	defer func() {
		if maintenanceBusy(err) {
			deferred = true
			err = nil
		}
		c.finish(err, deferred)
	}()
	for range maxBatches {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		if !c.idle(c.now(), false) || !c.hooks.Ready() || c.now().Sub(started) >= cycleBudget {
			deferred = true
			return true, nil
		}
		collected, collectErr := c.media.Collect(ctx, c.now().UTC().UnixMilli(), true)
		if collectErr != nil {
			return true, collectErr
		}
		if collected.Deferred {
			deferred = true
			return true, nil
		}
		// Check input again before admitting a different class of maintenance work.
		if !c.idle(c.now(), false) || !c.hooks.Ready() || c.now().Sub(started) >= cycleBudget {
			deferred = true
			return true, nil
		}
		snapshot, snapshotErr := c.data.Snapshot(ctx)
		if snapshotErr != nil {
			return true, snapshotErr
		}
		incremental := incrementalEligible(snapshot)
		if !c.idle(c.now(), false) || !c.hooks.Ready() || c.now().Sub(started) >= cycleBudget {
			deferred = true
			return true, nil
		}
		if incremental {
			if _, err = c.data.Incremental(ctx, incrementalPages); err != nil {
				return true, err
			}
		}
		if collected.Attachments == 0 && collected.Objects == 0 && !incremental {
			break
		}
	}
	if !c.idle(c.now(), false) || !c.hooks.Ready() || c.now().Sub(started) >= cycleBudget {
		deferred = true
		return true, nil
	}
	if err = c.data.Optimize(ctx, !c.optimized); err != nil {
		return true, err
	}
	c.optimized = true
	return true, nil
}

// Run owns the only automatic maintenance ticker. An idle cycle is checked once
// per second; stats are queried only during an admitted cycle, never every tick.
func (c *Coordinator) Run(ctx context.Context, failed func(error)) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := c.RunIdle(ctx); err != nil && ctx.Err() == nil && failed != nil {
				failed(err)
			}
		}
	}
}
