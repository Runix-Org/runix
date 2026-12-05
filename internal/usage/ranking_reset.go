package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runix/internal/launchable"
)

// RankingResetResult contains the full committed usage and query-preference state.
type RankingResetResult struct {
	Statistics  map[launchable.Identity]Statistics
	Preferences *QueryPreferences
}

// ResetRanking clears learned ranking for one identity, or globally when identity is empty.
func (s *Store) ResetRanking(
	ctx context.Context, identity launchable.Identity, nowMS int64,
) (result RankingResetResult, err error) {
	global := identity == (launchable.Identity{})
	if !global && !validIdentity(identity) {
		return RankingResetResult{}, errors.New("ranking reset needs a valid provider and a nonempty item ID")
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if acquireErr := s.acquire(ctx); acquireErr != nil {
		return RankingResetResult{}, acquireErr
	}
	defer func() { <-s.gate }()
	if s.closed {
		return RankingResetResult{}, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RankingResetResult{}, fmt.Errorf("begin ranking reset: %w", err)
	}
	defer func() {
		if err != nil {
			rollbackErr := tx.Rollback()
			if !errors.Is(rollbackErr, sql.ErrTxDone) {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()
	if global {
		if _, err = tx.ExecContext(ctx,
			"UPDATE launch_usage SET frecency_score=0,frecency_reference_ms=0"); err != nil {
			return RankingResetResult{}, fmt.Errorf("reset all ranking values: %w", err)
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM query_preferences"); err != nil {
			return RankingResetResult{}, fmt.Errorf("delete all query preferences: %w", err)
		}
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO launch_usage
			(provider_id,item_id,launch_count,last_success_ms,frecency_score,frecency_reference_ms)
			VALUES(?,?,0,NULL,0,0) ON CONFLICT(provider_id,item_id) DO UPDATE SET
			frecency_score=0,frecency_reference_ms=0`, identity.ProviderID, identity.ItemID)
		if err != nil {
			return RankingResetResult{}, fmt.Errorf("reset item ranking value: %w", err)
		}
		if _, err = tx.ExecContext(ctx,
			"DELETE FROM query_preferences WHERE provider_id=? AND item_id=?",
			identity.ProviderID, identity.ItemID); err != nil {
			return RankingResetResult{}, fmt.Errorf("delete item query preferences: %w", err)
		}
	}
	result.Statistics, err = loadStatistics(ctx, tx)
	if err != nil {
		return RankingResetResult{}, fmt.Errorf("load reset usage snapshot: %w", err)
	}
	result.Preferences, err = loadQueryPreferences(ctx, tx)
	if err != nil {
		return RankingResetResult{}, fmt.Errorf("load reset preference snapshot: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return RankingResetResult{}, fmt.Errorf("commit ranking reset: %w", err)
	}
	return result, nil
}
