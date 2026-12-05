package usage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"

	"runix/internal/launchable"
	"runix/internal/querykey"
)

type deleteIdentitySuite struct{ suite.Suite }

func TestDeleteIdentitySuite(t *testing.T) { suite.Run(t, new(deleteIdentitySuite)) }

func (s *deleteIdentitySuite) TestAtomicScopedCleanupAndRetry() {
	ctx := context.Background()
	store := openTestStore(s.T())
	target := launchable.Identity{ProviderID: "note", ItemID: "shared-id"}
	other := launchable.Identity{ProviderID: "desktop", ItemID: "shared-id"}
	key, ok := querykey.Prepare("sample")
	s.Require().True(ok)
	for _, id := range []launchable.Identity{target, other} {
		s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 1000}))
		_, err := store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: id, TimeMS: 1000})
		s.Require().NoError(err)
	}
	_, err := store.db.ExecContext(ctx, `CREATE TRIGGER reject_cleanup BEFORE DELETE ON query_preferences
		WHEN OLD.provider_id='note' BEGIN SELECT RAISE(ABORT,'injected cleanup failure'); END`)
	s.Require().NoError(err)
	s.Error(store.DeleteIdentity(ctx, target))
	values, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), values[target].Count, "failed query cleanup must roll back usage deletion")
	_, err = store.db.ExecContext(ctx, "DROP TRIGGER reject_cleanup")
	s.Require().NoError(err)
	s.Require().NoError(store.DeleteIdentity(ctx, target))
	s.Require().NoError(store.DeleteIdentity(ctx, target), "cleanup retry must be idempotent")
	values, err = store.Load(ctx)
	s.Require().NoError(err)
	s.NotContains(values, target)
	s.Equal(int64(1), values[other].Count)
	preferences, err := store.LoadQueryPreferences(ctx, 1000)
	s.Require().NoError(err)
	_, found := preferences.Lookup(key, target)
	s.False(found)
	_, found = preferences.Lookup(key, other)
	s.True(found, "same local ID in another provider must survive")
}

func (s *deleteIdentitySuite) TestCanceledAndClosedCleanupRetainUsage() {
	ctx := context.Background()
	store := openTestStore(s.T())
	id := launchable.Identity{ProviderID: "note", ItemID: "one"}
	s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: 1000}))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.ErrorIs(store.DeleteIdentity(canceled, id), context.Canceled)
	values, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), values[id].Count)
	s.Error(store.DeleteIdentity(ctx, launchable.Identity{}))
	s.Require().NoError(store.Close(ctx))
	s.ErrorIs(store.DeleteIdentity(ctx, id), ErrClosed)
}
