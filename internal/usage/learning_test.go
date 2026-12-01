package usage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/querykey"
)

type LearningSuite struct{ suite.Suite }

func TestLearningSuite(t *testing.T) { suite.Run(t, new(LearningSuite)) }

type gatedLearningStore struct {
	*Store
	loadStarted       chan struct{}
	loadRelease       chan struct{}
	loadView          *QueryPreferences
	loadErr           error
	selectStart       chan struct{}
	selectGate        chan struct{}
	selectView        *QueryPreferences
	selectErr         error
	deleteStart       chan struct{}
	deleteGate        chan struct{}
	deleteView        *QueryPreferences
	deleteErr         error
	commitAfterCancel bool
}

func newGatedLearningStore(t *testing.T) *gatedLearningStore {
	return &gatedLearningStore{
		Store: openTestStore(t), loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		selectStart: make(chan struct{}), selectGate: make(chan struct{}),
		deleteStart: make(chan struct{}), deleteGate: make(chan struct{}),
	}
}

func (g *gatedLearningStore) LoadQueryPreferences(ctx context.Context, _ int64) (*QueryPreferences, error) {
	close(g.loadStarted)
	select {
	case <-g.loadRelease:
		return g.loadView, g.loadErr
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *gatedLearningStore) SelectQueryPreference(ctx context.Context, _ QuerySelection) (*QueryPreferences, error) {
	close(g.selectStart)
	select {
	case <-g.selectGate:
		return g.selectView, g.selectErr
	case <-ctx.Done():
		if g.commitAfterCancel {
			return g.selectView, nil
		}
		return nil, ctx.Err()
	}
}

func (g *gatedLearningStore) DeleteQueryPreferences(
	ctx context.Context, _ launchable.Identity,
) (*QueryPreferences, error) {
	close(g.deleteStart)
	select {
	case <-g.deleteGate:
		return g.deleteView, g.deleteErr
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *gatedLearningStore) ClearQueryPreferences(ctx context.Context) (*QueryPreferences, error) {
	return g.DeleteQueryPreferences(ctx, launchable.Identity{ProviderID: "desktop", ItemID: "clear"})
}

func (s *LearningSuite) TestFailureKeepsCommittedViewAndSnapshotsAreImmutable() {
	identity := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	key, ok := querykey.Prepare("editor")
	s.Require().True(ok)
	committed := &QueryPreferences{count: 1, values: map[querykey.Key]map[launchable.Identity]QueryPreference{
		key: {identity: {Strength: 1, ReferenceMS: 100, LastSelectionMS: 100}},
	}}
	store := newGatedLearningStore(s.T())
	store.loadView = committed
	close(store.loadRelease)
	store.selectView = &QueryPreferences{}
	store.selectErr = errors.New("write failed")
	learning := newLearning(store, nil)
	s.Require().Eventually(func() bool { return learning.Snapshot().Known() }, time.Second, time.Millisecond)
	before := learning.Snapshot()
	_, err := learning.Select(QuerySelection{Key: key, Identity: identity, TimeMS: 200})
	s.Require().NoError(err)
	<-store.selectStart
	s.Equal(1, before.Len())
	s.Equal(1, learning.Snapshot().Len())
	close(store.selectGate)
	s.Require().Eventually(func() bool {
		return !learning.Snapshot().Operation().Pending
	}, time.Second, time.Millisecond)
	after := learning.Snapshot()
	s.Equal(1, after.Len())
	value, found := after.Lookup(key, identity)
	s.Require().True(found)
	s.Equal(float64(1), value.Strength)
	s.Error(after.Operation().Err)
	s.Equal(1, before.Len())
	s.NoError(learning.Close(context.Background()))
}

func (s *LearningSuite) TestInitialLoadFailureDoesNotBlockQueuedDeletion() {
	identity := launchable.Identity{ProviderID: "desktop", ItemID: "gone"}
	store := newGatedLearningStore(s.T())
	store.loadErr = errors.New("read failed")
	store.deleteView = &QueryPreferences{}
	learning := newLearning(store, nil)
	<-store.loadStarted
	_, err := learning.Select(QuerySelection{})
	s.ErrorIs(err, ErrLearningUnknown)
	id, err := learning.Delete(identity)
	s.Require().NoError(err)
	s.Greater(id, uint64(0))
	close(store.loadRelease)
	<-store.deleteStart
	close(store.deleteGate)
	s.Require().Eventually(func() bool {
		return !learning.Snapshot().Operation().Pending
	}, time.Second, time.Millisecond)
	s.True(learning.Snapshot().Known())
	s.NoError(learning.Close(context.Background()))
}

func (s *LearningSuite) TestCloseCancelsActiveOperationAndJoins() {
	identity := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	key, ok := querykey.Prepare("editor")
	s.Require().True(ok)
	store := newGatedLearningStore(s.T())
	store.loadView = &QueryPreferences{}
	close(store.loadRelease)
	learning := newLearning(store, nil)
	s.Require().Eventually(func() bool { return learning.Snapshot().Known() }, time.Second, time.Millisecond)
	_, err := learning.Select(QuerySelection{Key: key, Identity: identity, TimeMS: 1})
	s.Require().NoError(err)
	<-store.selectStart
	s.NoError(learning.Close(context.Background()))
	s.False(learning.Snapshot().Operation().Pending)
	s.Error(learning.Snapshot().Operation().Err)
}

func (s *LearningSuite) TestCommitWinningCancellationRacePublishesCommit() {
	identity := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	key, ok := querykey.Prepare("editor")
	s.Require().True(ok)
	committed := &QueryPreferences{count: 1, values: map[querykey.Key]map[launchable.Identity]QueryPreference{
		key: {identity: {Strength: 2, ReferenceMS: 1, LastSelectionMS: 1}},
	}}
	store := newGatedLearningStore(s.T())
	store.commitAfterCancel = true
	store.loadView = &QueryPreferences{}
	close(store.loadRelease)
	store.selectView = committed
	learning := newLearning(store, nil)
	s.Require().Eventually(func() bool { return learning.Snapshot().Known() }, time.Second, time.Millisecond)
	_, err := learning.Select(QuerySelection{Key: key, Identity: identity, TimeMS: 1})
	s.Require().NoError(err)
	<-store.selectStart

	s.NoError(learning.Close(context.Background()))
	value, found := learning.Snapshot().Lookup(key, identity)
	s.True(found)
	s.Equal(float64(2), value.Strength)
}
