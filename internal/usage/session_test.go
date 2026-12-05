package usage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"runix/internal/frecency"
	"runix/internal/launchable"

	"github.com/stretchr/testify/suite"
)

func newSession(changed func(), open func(context.Context) (sessionStore, error)) *Session {
	return newSessionAt(changed, open, time.Now)
}

func newSessionAt(changed func(), open func(context.Context) (sessionStore, error), now func() time.Time) *Session {
	var once sync.Once
	var openedStore sessionStore
	var openErr error
	openOnce := func(ctx context.Context) (sessionStore, error) {
		once.Do(func() { openedStore, openErr = open(ctx) })
		return openedStore, openErr
	}
	return newSessionWorkersAt(changed, openOnce, func(ctx context.Context) (PreferenceStorage, error) {
		store, err := openOnce(ctx)
		if err != nil {
			return nil, err
		}
		storage, ok := store.(PreferenceStorage)
		if !ok {
			return nil, errors.New("test session store has no preference storage")
		}
		return storage, nil
	}, now)
}

type SessionSuite struct{ suite.Suite }

func TestSessionSuite(t *testing.T) { suite.Run(t, new(SessionSuite)) }

func (s *SessionSuite) TestCountsAndLastSuccessPersistAcrossRestart() {
	env := Environment{StateHome: filepath.Join(s.T().TempDir(), "state")}
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	first := NewSession(env, openTestPreferenceOpener(s.T(), env), nil)
	s.False(first.Favorites().Known())
	first.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	first.Close()
	firstSnapshot := first.Snapshot()

	second := NewSession(env, openTestPreferenceOpener(s.T(), env), nil)
	defer second.Close()
	s.Eventually(func() bool { return second.Snapshot().Counts[id.String()] == 1 }, time.Second, time.Millisecond)
	s.Eventually(func() bool { return second.Favorites().Known() }, time.Second, time.Millisecond)
	s.Equal(firstSnapshot.LastSuccess[id.String()], second.Snapshot().LastSuccess[id.String()])
}

func (s *SessionSuite) TestSnapshotOwnsAllMaps() {
	testEnv := Environment{StateHome: filepath.Join(s.T().TempDir(), "state")}
	session := NewSession(testEnv, openTestPreferenceOpener(s.T(), testEnv), nil)
	defer session.Close()
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	snapshot := session.Snapshot()
	firstTime := snapshot.LastSuccess[id.String()]
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	s.Equal(int64(1), snapshot.Counts[id.String()])
	s.Equal(firstTime, snapshot.LastSuccess[id.String()])
	s.Equal(1.0, snapshot.Frecency[id.String()].Score)
	s.Equal(int64(2), session.Snapshot().Counts[id.String()])
	s.GreaterOrEqual(session.Snapshot().LastSuccess[id.String()], firstTime)
	s.Greater(session.Snapshot().Frecency[id.String()].Score, 1.0)
}

type blockingStore struct {
	*Store
	loadStarted chan struct{}
	loadRelease chan struct{}
	loads       map[launchable.Identity]Statistics
	writeErr    error
	writes      []SuccessEvent
}

func (b *blockingStore) Load(ctx context.Context) (map[launchable.Identity]Statistics, error) {
	close(b.loadStarted)
	select {
	case <-b.loadRelease:
		return b.loads, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *blockingStore) Increment(ctx context.Context, event SuccessEvent) error {
	b.writes = append(b.writes, event)
	if b.writeErr != nil {
		return b.writeErr
	}
	return b.Store.Increment(ctx, event)
}

type preferenceSessionStore struct {
	blockingStore *blockingStore
	*gatedPreferenceStore
}

func newPreferenceSessionStore(t *testing.T, loaded map[launchable.Identity]Statistics) *preferenceSessionStore {
	t.Helper()
	favorites := newGatedPreferenceStore(t)
	return &preferenceSessionStore{
		blockingStore: &blockingStore{
			Store: favorites.Store, loadStarted: make(chan struct{}), loadRelease: make(chan struct{}), loads: loaded,
		},
		gatedPreferenceStore: favorites,
	}
}

func (s *preferenceSessionStore) Load(ctx context.Context) (map[launchable.Identity]Statistics, error) {
	return s.blockingStore.Load(ctx)
}

func (s *preferenceSessionStore) Increment(ctx context.Context, event SuccessEvent) error {
	return s.blockingStore.Increment(ctx, event)
}

func (s *SessionSuite) TestStartupLoadMergesSuccessOnceAndNotifies() {
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	const eventMS int64 = 14 * 24 * 60 * 60 * 1000
	store := &blockingStore{
		Store:       openTestStore(s.T()),
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: map[launchable.Identity]Statistics{id: {
			Count: 7, LastSuccess: sql.NullInt64{Int64: 500, Valid: true},
			Frecency: frecency.Value{Score: 2, ReferenceMS: 0},
		}},
	}
	changed := make(chan struct{}, 8)
	session := newSessionAt(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	},
		func(context.Context) (sessionStore, error) { return store, nil },
		func() time.Time { return time.UnixMilli(eventMS) })
	<-store.loadStarted
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	beforeLoad := session.Snapshot()
	s.True(beforeLoad.Loading)
	<-changed
	close(store.loadRelease)
	s.Eventually(func() bool { return session.Snapshot().Counts[id.String()] == 8 }, time.Second, time.Millisecond)
	select {
	case <-changed:
	case <-time.After(time.Second):
		s.Fail("load did not notify changed callback")
	}
	afterLoad := session.Snapshot()
	s.False(afterLoad.Loading)
	s.Equal(eventMS, afterLoad.LastSuccess[id.String()])
	s.Equal(frecency.Value{Score: 2, ReferenceMS: eventMS}, afterLoad.Frecency[id.String()])
	s.Equal(int64(1), beforeLoad.Counts[id.String()])
	s.Equal(frecency.Value{Score: 1, ReferenceMS: eventMS}, beforeLoad.Frecency[id.String()])
	session.Close()
	s.Len(store.writes, 1)
	s.Equal(eventMS, store.writes[0].UnixMS)
}

func (s *SessionSuite) TestFavoritesPublishCommittedOrderAndNotify() {
	favorite := launchable.Identity{ProviderID: "desktop", ItemID: "saved.desktop"}
	store := newPreferenceSessionStore(s.T(), map[launchable.Identity]Statistics{})
	store.loadResult = []launchable.Identity{favorite}
	changed := make(chan struct{}, 4)
	session := newSession(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	},
		func(context.Context) (sessionStore, error) { return store, nil })
	s.NotNil(session.Favorites())
	s.False(session.Favorites().Known())
	s.True(session.Snapshot().Loading)
	<-store.loadStarted
	<-store.blockingStore.loadStarted
	close(store.loadGate)
	s.Eventually(func() bool {
		snapshot := session.Favorites()
		return snapshot.Known() && snapshot.Len() == 1 && snapshot.Contains(favorite)
	}, time.Second, time.Millisecond)
	select {
	case <-changed:
	case <-time.After(time.Second):
		s.Fail("committed favorites did not notify the session callback")
	}
	before := session.Favorites()
	s.True(session.Snapshot().Loading, "favorites alone do not complete initial home data")
	close(store.blockingStore.loadRelease)
	session.Close()
	s.False(session.Snapshot().Loading)
	s.Equal(favorite, before.At(0))
	s.True(before.Contains(favorite))
}

func (s *SessionSuite) TestStatisticsWaitForInitialFavorites() {
	favorite := launchable.Identity{ProviderID: "desktop", ItemID: "saved.desktop"}
	store := newPreferenceSessionStore(s.T(), map[launchable.Identity]Statistics{favorite: {Count: 7}})
	store.loadResult = []launchable.Identity{favorite}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	<-store.loadStarted
	<-store.blockingStore.loadStarted
	close(store.blockingStore.loadRelease)
	s.Eventually(func() bool { return session.Snapshot().Counts[favorite.String()] == 7 },
		time.Second, time.Millisecond)
	s.True(session.Snapshot().Loading, "statistics alone do not complete initial home data")
	close(store.loadGate)
	s.Eventually(func() bool { return !session.Snapshot().Loading }, time.Second, time.Millisecond)
	s.True(session.Favorites().Contains(favorite))
	session.Close()
}

func (s *SessionSuite) TestSetFavoriteRoutesAndPublishesOnlyCommittedChanges() {
	favorite := launchable.Identity{ProviderID: "desktop", ItemID: "saved.desktop"}
	other := launchable.Identity{ProviderID: "desktop", ItemID: "other.desktop"}
	store := newPreferenceSessionStore(s.T(), map[launchable.Identity]Statistics{})
	store.loadResult = []launchable.Identity{favorite}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	<-store.loadStarted
	close(store.loadGate)
	s.Eventually(func() bool { return session.Favorites().Known() }, time.Second, time.Millisecond)
	close(store.blockingStore.loadRelease)
	prior := session.Favorites()
	op, err := session.SetFavorite(other, true)
	s.Require().NoError(err)
	s.Equal(uint64(1), op)
	call := awaitPreference(s.T(), store.writeStart)
	s.Equal(other, call.id)
	s.Equal([]launchable.Identity{favorite}, snapshotOrder(session.Favorites()))
	_, err = session.SetFavorite(favorite, false)
	s.ErrorIs(err, ErrPreferencesBusy)
	store.writeResult = []launchable.Identity{favorite, other}
	close(store.writeGate)
	s.Eventually(func() bool { return session.Favorites().Contains(other) }, time.Second, time.Millisecond)
	s.Equal([]launchable.Identity{favorite, other}, snapshotOrder(session.Favorites()))
	s.Equal([]launchable.Identity{favorite}, snapshotOrder(prior))
	store.writeGate = make(chan struct{})
	store.writeErr = errors.New("favorite save failed")
	op, err = session.SetFavorite(other, false)
	s.Require().NoError(err)
	s.Equal(uint64(2), op)
	awaitPreference(s.T(), store.writeStart)
	_, err = session.SetFavorite(favorite, false)
	s.ErrorIs(err, ErrPreferencesBusy)
	close(store.writeGate)
	s.Eventually(func() bool {
		return !session.Favorites().Operation().Pending && session.Favorites().Operation().Err != nil
	}, time.Second, time.Millisecond)
	s.Equal([]launchable.Identity{favorite, other}, snapshotOrder(session.Favorites()))
	session.Close()
	s.Contains(session.Snapshot().Warning, "Favorites could not be saved")
}

func (s *SessionSuite) TestStartupKeepsLatestLoadedTimeAndOmitsUnknown() {
	later := launchable.Identity{ProviderID: "desktop", ItemID: "later.desktop"}
	earlier := launchable.Identity{ProviderID: "desktop", ItemID: "earlier.desktop"}
	unknown := launchable.Identity{ProviderID: "desktop", ItemID: "unknown.desktop"}
	store := &blockingStore{
		Store:       openTestStore(s.T()),
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: map[launchable.Identity]Statistics{
			later:   {Count: 3, LastSuccess: sql.NullInt64{Int64: math.MaxInt64, Valid: true}},
			earlier: {Count: 2, LastSuccess: sql.NullInt64{Int64: 400, Valid: true}},
			unknown: {Count: 1},
		},
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	<-store.loadStarted
	session.Success(launchable.Activation{Target: launchable.Target{Identity: later}})
	beforeLoad := session.Snapshot()
	captured := beforeLoad.LastSuccess[later.String()]
	close(store.loadRelease)
	s.Eventually(func() bool { return session.Snapshot().Counts[later.String()] == 4 }, time.Second, time.Millisecond)
	snapshot := session.Snapshot()
	s.Equal(int64(math.MaxInt64), snapshot.LastSuccess[later.String()])
	s.Equal(int64(400), snapshot.LastSuccess[earlier.String()])
	s.NotContains(snapshot.LastSuccess, unknown.String())
	s.Equal(int64(1), beforeLoad.Counts[later.String()])
	s.Equal(captured, beforeLoad.LastSuccess[later.String()])
	session.Close()
}

func (s *SessionSuite) TestSuccessEventTimeIsCapturedBeforeDelayedWrite() {
	id := launchable.Identity{ProviderID: "desktop", ItemID: "delayed.desktop"}
	store := &blockingStore{
		Store:       openTestStore(s.T()),
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: make(map[launchable.Identity]Statistics),
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	<-store.loadStarted
	before := time.Now().UnixMilli()
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	captured := session.Snapshot().LastSuccess[id.String()]
	after := time.Now().UnixMilli()
	close(store.loadRelease)
	session.Close()
	s.Require().Len(store.writes, 1)
	s.Equal(captured, store.writes[0].UnixMS)
	s.GreaterOrEqual(store.writes[0].UnixMS, before)
	s.LessOrEqual(store.writes[0].UnixMS, after)
	s.Equal(id, store.writes[0].Identity)
}

func (s *SessionSuite) TestSuccessClockRollbackKeepsFrecencyReferenceMonotonic() {
	id := launchable.Identity{ProviderID: "desktop", ItemID: "rollback.desktop"}
	store := &blockingStore{
		Store:       openTestStore(s.T()),
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: map[launchable.Identity]Statistics{
			id: {
				Count: 1, LastSuccess: sql.NullInt64{Int64: 100, Valid: true},
				Frecency: frecency.Value{Score: 2, ReferenceMS: 100},
			},
		},
	}
	times := []int64{100, 50}
	index := 0
	session := newSessionAt(nil, func(context.Context) (sessionStore, error) { return store, nil }, func() time.Time {
		stamp := times[index]
		index++
		return time.UnixMilli(stamp)
	})
	<-store.loadStarted
	close(store.loadRelease)
	s.Eventually(func() bool { return session.Snapshot().Counts[id.String()] == 1 }, time.Second, time.Millisecond)
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	afterFirst := session.Snapshot()
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	afterRollback := session.Snapshot()
	s.Equal(int64(100), afterRollback.LastSuccess[id.String()])
	s.Equal(int64(100), afterRollback.Frecency[id.String()].ReferenceMS)
	s.InDelta(3+math.Exp2(-50/float64(frecency.HalfLife.Milliseconds())),
		afterRollback.Frecency[id.String()].Score, 1e-12)
	s.Equal(int64(3), afterRollback.Counts[id.String()])
	s.Equal(int64(2), afterFirst.Counts[id.String()])
	s.Equal(frecency.Value{Score: 3, ReferenceMS: 100}, afterFirst.Frecency[id.String()])
	session.Close()
}

func (s *SessionSuite) TestSuccessFrecencyUsesCapturedClockAndSnapshot() {
	id := launchable.Identity{ProviderID: "desktop", ItemID: "fixed.desktop"}
	store := &blockingStore{
		Store:       openTestStore(s.T()),
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: make(map[launchable.Identity]Statistics),
	}
	const eventMS int64 = -12
	session := newSessionAt(nil, func(context.Context) (sessionStore, error) { return store, nil },
		func() time.Time { return time.UnixMilli(eventMS) })
	<-store.loadStarted
	before := session.Snapshot()
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	after := session.Snapshot()
	s.Equal(frecency.Value{Score: 1, ReferenceMS: eventMS}, after.Frecency[id.String()])
	s.NotContains(before.Frecency, id.String())
	close(store.loadRelease)
	session.Close()
	s.Require().Len(store.writes, 1)
	s.Equal(eventMS, store.writes[0].UnixMS)
}

func (s *SessionSuite) TestLoadFailureRetainsAndWritesSuccess() {
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	store := &failingLoadStore{Store: openTestStore(s.T()), loadStarted: make(chan struct{})}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	session.Close()
	s.Equal(int64(1), session.Snapshot().Counts[id.String()])
	s.Contains(session.Snapshot().Warning, "unsaved")
	s.False(session.Snapshot().Loading, "load failure must not block home")
	s.Equal(1, store.writes)
}

type failingLoadStore struct {
	*Store
	loadStarted chan struct{}
	writes      int
}

func (f *failingLoadStore) Load(context.Context) (map[launchable.Identity]Statistics, error) {
	close(f.loadStarted)
	return nil, errors.New("load failed")
}

func (f *failingLoadStore) Increment(ctx context.Context, event SuccessEvent) error {
	f.writes++
	return f.Store.Increment(ctx, event)
}

type failingPreferenceSessionStore struct{ *failingLoadStore }

func (f *failingPreferenceSessionStore) LoadFavorites(context.Context) ([]launchable.Identity, error) {
	return nil, errors.New("favorites load failed")
}

func (f *failingPreferenceSessionStore) SetFavorite(
	context.Context, launchable.Identity, bool,
) ([]launchable.Identity, error) {
	return nil, errors.New("unexpected favorite write")
}

func (s *SessionSuite) TestPreferenceLoadFailureKeepsUsageWarning() {
	store := &failingPreferenceSessionStore{
		failingLoadStore: &failingLoadStore{Store: openTestStore(s.T()), loadStarted: make(chan struct{})},
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	session.Success(launchable.Activation{Target: launchable.Target{
		Identity: launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"},
	}})
	s.Eventually(func() bool { return session.Favorites().Err() != nil }, time.Second, time.Millisecond)
	session.Close()
	s.Contains(session.Snapshot().Warning, "Launch statistics could not be loaded")
	s.Contains(session.Snapshot().Warning, "Favorites could not be loaded")
	s.False(session.Snapshot().Loading, "favorite load failure must not block home")
}

func (s *SessionSuite) TestOpenFailureCompletesStartup() {
	session := newSession(nil, func(context.Context) (sessionStore, error) {
		return nil, errors.New("state unavailable")
	})
	defer session.Close()
	s.Eventually(func() bool { return !session.Snapshot().Loading }, time.Second, time.Millisecond)
	s.Contains(session.Snapshot().Warning, "could not be opened")
	s.False(session.Favorites().Known())
}
