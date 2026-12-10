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
	subs      map[chan struct{}]struct{}
}

// OptimizeHooks provide UI decisions without coupling this package to Qt.
type OptimizeHooks struct {
	ConfirmCleanup func(*datadb.CompactionPlan, error) (bool, error)
	ConfirmCompact func(datadb.CompactionPlan) (bool, error)
	Progress       func(string)
}

// OptimizeResult preserves cleanup and physical-size observations if compaction fails.
type OptimizeResult struct {
	Collection       media.CollectionResult
	Before           datadb.Snapshot
	After            datadb.Snapshot
	Compaction       *datadb.CompactionResult
	CompactSkipped   string
	CleanupCompleted bool
	Cancelled        bool
}

// Subscribe returns bounded coalescing coordinator change notifications.
func (c *Coordinator) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	c.mu.Lock()
	if c.subs == nil {
		c.subs = make(map[chan struct{}]struct{})
	}
	c.subs[ch] = struct{}{}
	c.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			c.mu.Lock()
			delete(c.subs, ch)
			close(ch)
			c.mu.Unlock()
		})
	}
}

func (c *Coordinator) changedLocked() {
	for ch := range c.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// FilePath returns the actual DATA database path owned by this coordinator.
func (c *Coordinator) FilePath() string { return c.data.FilePath() }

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
	c.changedLocked()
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
	c.changedLocked()
}

// Collect removes one bounded batch of unused Media, never trash. Bytes are logical
// encoded bytes actually deleted, not a physical file-size reduction.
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
	c.phase("Compacting database…")
	// Store.Compact acquires ordinary admission only after every flush has won.
	return c.data.Compact(ctx)
}

const (
	optimizeThresholdBytes         = 1 << 20
	optimizeAbsoluteThresholdBytes = 16 << 20
)

func shouldOfferCompact(snapshot datadb.Snapshot) bool {
	maxInt64 := int64(^uint64(0) >> 1)
	if snapshot.PageSize <= 0 || snapshot.PageCount < 0 || snapshot.FreePages < 0 ||
		snapshot.FreePages > maxInt64/snapshot.PageSize {
		return false
	}
	if snapshot.PageCount > 0 && (snapshot.PageCount > maxInt64/snapshot.PageSize ||
		snapshot.FreePages > snapshot.PageCount) {
		return false
	}
	reusable := snapshot.ReusableBytes()
	if reusable < 0 {
		return false
	}
	if reusable >= optimizeAbsoluteThresholdBytes {
		return true
	}
	if snapshot.PageCount == 0 {
		return false
	}
	logical := snapshot.PageCount * snapshot.PageSize
	minimumRatio := logical / 10
	if logical%10 != 0 {
		minimumRatio++
	}
	return reusable >= optimizeThresholdBytes && reusable >= minimumRatio
}

const insufficientSpace = "Not enough free disk space to compact the database."

func planUnavailableReason(plan datadb.CompactionPlan) string {
	if plan.RequiredBytes <= 0 {
		return "Compaction space requirements are not available."
	}
	if plan.DBFreeBytes < plan.RequiredBytes || plan.TempFreeBytes < plan.RequiredBytes {
		return insufficientSpace
	}
	return "Compaction is not currently useful."
}

func compactPlanSafe(plan datadb.CompactionPlan) bool {
	return plan.RequiredBytes > 0 && plan.DBFreeBytes >= plan.RequiredBytes &&
		plan.TempFreeBytes >= plan.RequiredBytes
}

func plansNoRiskier(before, after datadb.CompactionPlan) bool {
	return after.RequiredBytes <= before.RequiredBytes
}

func (c *Coordinator) phase(operation string) {
	c.mu.Lock()
	c.status.Operation = operation
	c.changedLocked()
	c.mu.Unlock()
}

// Optimize performs one bounded cleanup and optionally a freshly preflighted compaction.
func (c *Coordinator) Optimize(ctx context.Context, hooks OptimizeHooks) (result OptimizeResult, returnErr error) {
	release, err := c.begin("optimize")
	if err != nil {
		return result, err
	}
	defer release()
	defer func() { c.finish(returnErr, result.Cancelled && !result.CleanupCompleted) }()
	progress := func(text string) {
		if hooks.Progress != nil {
			hooks.Progress(text)
		}
	}
	progress("Checking storage…")
	var cleanupAttempted bool
	defer func() {
		if !cleanupAttempted {
			return
		}
		result.After = datadb.Snapshot{}
		after, snapshotErr := c.data.Snapshot(context.WithoutCancel(ctx))
		if snapshotErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("read storage after Optimize: %w", snapshotErr))
			return
		}
		result.After = after
	}()
	var snapshotErr error
	result.Before, snapshotErr = c.data.Snapshot(ctx)
	initialPlan, preflightErr := c.data.Preflight(ctx)
	if snapshotErr != nil {
		result.Before = datadb.Snapshot{}
		preflightErr = snapshotErr
	}
	var initialPlanPtr *datadb.CompactionPlan
	var initialUnavailable error
	if preflightErr != nil {
		initialUnavailable = preflightErr
	} else if shouldOfferCompact(initialPlan.Snapshot) {
		if compactPlanSafe(initialPlan) {
			initialPlanPtr = &initialPlan
		} else {
			initialUnavailable = errors.New(planUnavailableReason(initialPlan))
		}
	}
	if hooks.ConfirmCleanup == nil {
		return result, errors.New("cleanup confirmation is required")
	}
	c.phase("confirm cleanup")
	approved, err := hooks.ConfirmCleanup(initialPlanPtr, initialUnavailable)
	if err != nil {
		return result, err
	}
	if !approved {
		result.Cancelled = true
		result.CompactSkipped = "cleanup was not confirmed"
		return result, nil
	}
	progress("Removing unused images…")
	c.phase("collect")
	cleanupAttempted = true
	result.Collection, err = c.media.Collect(ctx, c.now().UTC().UnixMilli(), false)
	if err != nil {
		return result, err
	}
	result.CleanupCompleted = true
	progress("Preparing the database…")
	c.phase("preflight")
	freshPlan, err := c.data.Preflight(ctx)
	if err != nil {
		result.CompactSkipped = err.Error()
		return result, nil
	}
	if !shouldOfferCompact(freshPlan.Snapshot) {
		return result, nil
	}
	if !compactPlanSafe(freshPlan) {
		result.CompactSkipped = planUnavailableReason(freshPlan)
		return result, nil
	}
	var confirmedPlan datadb.CompactionPlan
	if initialPlanPtr != nil {
		confirmedPlan = *initialPlanPtr
	}
	if initialPlanPtr == nil || !plansNoRiskier(confirmedPlan, freshPlan) {
		if hooks.ConfirmCompact == nil {
			result.CompactSkipped = "compaction confirmation is required"
			return result, nil
		}
		c.phase("confirm compaction")
		approved, err = hooks.ConfirmCompact(freshPlan)
		if err != nil {
			return result, err
		}
		if !approved {
			result.Cancelled = true
			result.CompactSkipped = "compaction was not confirmed"
			return result, nil
		}
		confirmedPlan = freshPlan
	}
	resumeBackground := c.data.SuspendBackground()
	defer resumeBackground()
	resume, err := c.hooks.Quiesce(ctx)
	if err != nil {
		result.CompactSkipped = err.Error()
		return result, err
	}
	defer func() {
		if resume != nil {
			resume()
		}
	}()
	var finalPlan datadb.CompactionPlan
	for {
		finalPlan, err = c.data.Preflight(ctx)
		if err != nil {
			result.CompactSkipped = err.Error()
			return result, nil
		}
		if !shouldOfferCompact(finalPlan.Snapshot) {
			return result, nil
		}
		if !compactPlanSafe(finalPlan) {
			result.CompactSkipped = planUnavailableReason(finalPlan)
			return result, nil
		}
		if plansNoRiskier(confirmedPlan, finalPlan) {
			break
		}
		if hooks.ConfirmCompact == nil {
			result.CompactSkipped = "compaction confirmation is required"
			return result, nil
		}
		resume()
		resume = nil
		c.phase("confirm compaction")
		approved, err = hooks.ConfirmCompact(finalPlan)
		if err != nil {
			return result, err
		}
		if !approved {
			result.Cancelled = true
			result.CompactSkipped = "compaction was not confirmed"
			return result, nil
		}
		confirmedPlan = finalPlan
		resume, err = c.hooks.Quiesce(ctx)
		if err != nil {
			result.CompactSkipped = err.Error()
			return result, err
		}
	}
	progress("Compacting database…")
	c.phase("Compacting database…")
	compacted, err := c.data.Compact(ctx)
	if err != nil {
		result.CompactSkipped = err.Error()
		return result, err
	}
	result.Compaction = &compacted
	return result, nil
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
