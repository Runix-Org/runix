package storagesettings

import (
	"context"
	"errors"
	"fmt"

	"runix/internal/confirmation"
	"runix/internal/datadb"
	"runix/internal/datamaintenance"
)

func (a *Adapter) confirm(ctx context.Context, title, message, label string) (bool, error) {
	if a.confirmations == nil {
		return false, errors.New("storage confirmation is not available")
	}
	ticket, err := a.confirmations.Submit(ctx, confirmation.Request{
		Kind: confirmation.Warning, Title: title, Message: message,
		ConfirmLabel: label, CancelLabel: "Cancel", Source: "settings:storage",
		InitialAction: confirmation.CancelAction,
	})
	if err != nil {
		return false, err
	}
	select {
	case outcome := <-ticket.Result:
		return outcome == confirmation.Confirmed, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func compactionMessage(plan datadb.CompactionPlan) string {
	return "The database may also be compacted to free up disk space.\n\n" +
		"Current database size: " + formatBytes(plan.Snapshot.PhysicalBytes()) + "\n" +
		"Required free space on each filesystem: " + formatBytes(plan.RequiredBytes) + "\n" +
		"Database filesystem available: " + formatBytes(plan.DBFreeBytes) + "\n" +
		"Temporary-file filesystem available: " + formatBytes(plan.TempFreeBytes) + "\n\n" +
		"Saving changes may be temporarily unavailable while the database is being compacted. " +
		"Do not close runix during this step. " +
		"Compaction does not empty Recently Deleted, create a backup or securely erase deleted data."
}

func (a *Adapter) confirmCompact() {
	a.start("compact", func(ctx context.Context) (string, error) {
		a.progress("Checking storage…")
		plan, err := a.coordinator.Preflight(ctx)
		if err != nil {
			return "", err
		}
		for {
			confirmed, confirmErr := a.confirm(ctx, "Compact database?", compactionMessage(plan), "Compact database")
			if confirmErr != nil || !confirmed {
				return "", confirmErr
			}
			fresh, preflightErr := a.coordinator.Preflight(ctx)
			if preflightErr != nil {
				return "", preflightErr
			}
			if fresh.RequiredBytes <= plan.RequiredBytes {
				break
			}
			plan = fresh
		}
		a.progress("Preparing the database…")
		result, err := a.coordinator.Compact(ctx)
		if err != nil {
			return "", err
		}
		return physicalResult(result.Before, result.After), nil
	})
}

func (a *Adapter) optimize() {
	a.start("optimize", func(ctx context.Context) (string, error) {
		result, err := a.coordinator.Optimize(ctx, datamaintenance.OptimizeHooks{
			ConfirmCleanup: func(plan *datadb.CompactionPlan, unavailable error) (bool, error) {
				message := "Unused images will be removed. Your notes, deleted notes and other saved data will be kept."
				if plan != nil {
					message += "\n\n" + compactionMessage(*plan)
				} else if unavailable != nil {
					message += "\n\nOnly unused images will be removed. " + errorText(unavailable)
				}
				return a.confirm(ctx, "Optimize storage?", message, "Optimize")
			},
			ConfirmCompact: func(plan datadb.CompactionPlan) (bool, error) {
				return a.confirm(ctx, "Compact database?", compactionMessage(plan), "Compact database")
			},
			Progress: a.progress,
		})
		return optimizationMessage(result, err), err
	})
}

func optimizationMessage(result datamaintenance.OptimizeResult, operationErr error) string {
	if !result.CleanupCompleted {
		return ""
	}
	cleanup := "No unused images to remove."
	if result.Collection.Bytes > 0 {
		cleanup = fmt.Sprintf("Removed %s of unused images.", formatBytes(result.Collection.Bytes))
	}
	if result.Compaction != nil {
		cleanup = messageWithReason(cleanup, "The database was compacted.")
	} else if result.CompactSkipped != "" || operationErr != nil {
		partial := "The database was not compacted."
		if result.Collection.Bytes > 0 {
			partial = "Images cleaned up. " + partial
		}
		cleanup = messageWithReason(cleanup, partial)
	}
	cleanup = messageWithReason(cleanup, privateText(result.CompactSkipped))
	if operationErr == nil && result.CompactSkipped == "" {
		cleanup = messageWithReason(cleanup, "Optimization complete.")
	}
	return messageWithReason(cleanup, physicalResult(result.Before, result.After))
}
