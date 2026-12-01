package usage

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"runix/internal/launchable"

	"github.com/stretchr/testify/suite"
)

type SessionSuite struct{ suite.Suite }

func TestSessionSuite(t *testing.T) { suite.Run(t, new(SessionSuite)) }

func (s *SessionSuite) TestCountsAndLastSuccessPersistAcrossRestart() {
	env := Environment{StateHome: filepath.Join(s.T().TempDir(), "state")}
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	first := NewSession(env, nil)
	s.False(first.Favorites().Known())
	first.Success(id)
	first.Close()
	firstSnapshot := first.Snapshot()

	second := NewSession(env, nil)
	defer second.Close()
	s.Eventually(func() bool { return second.Snapshot().Counts[id.String()] == 1 }, time.Second, time.Millisecond)
	s.Eventually(func() bool { return second.Favorites().Known() }, time.Second, time.Millisecond)
	s.Equal(firstSnapshot.LastSuccess[id.String()], second.Snapshot().LastSuccess[id.String()])
}

func (s *SessionSuite) TestSnapshotOwnsBothMaps() {
	session := NewSession(Environment{StateHome: filepath.Join(s.T().TempDir(), "state")}, nil)
	defer session.Close()
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	session.Success(id)
	snapshot := session.Snapshot()
	firstTime := snapshot.LastSuccess[id.String()]
	session.Success(id)
	s.Equal(int64(1), snapshot.Counts[id.String()])
	s.Equal(firstTime, snapshot.LastSuccess[id.String()])
	s.Equal(int64(2), session.Snapshot().Counts[id.String()])
	s.GreaterOrEqual(session.Snapshot().LastSuccess[id.String()], firstTime)
}

type blockingStore struct {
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

func (b *blockingStore) Increment(_ context.Context, event SuccessEvent) error {
	b.writes = append(b.writes, event)
	return b.writeErr
}

func (b *blockingStore) Close(context.Context) error { return nil }

type preferenceSessionStore struct {
	*blockingStore
	*gatedPreferenceStore
}

func (s *SessionSuite) TestStartupLoadMergesSuccessOnceAndNotifies() {
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	store := &blockingStore{
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: map[launchable.Identity]Statistics{id: {Count: 7, LastSuccess: sql.NullInt64{Int64: 500, Valid: true}}},
	}
	changed := make(chan struct{}, 8)
	session := newSession(func() { changed <- struct{}{} },
		func(context.Context) (sessionStore, error) { return store, nil })
	<-store.loadStarted
	session.Success(id)
	<-changed
	close(store.loadRelease)
	s.Eventually(func() bool { return session.Snapshot().Counts[id.String()] == 8 }, time.Second, time.Millisecond)
	select {
	case <-changed:
	case <-time.After(time.Second):
		s.Fail("load did not notify changed callback")
	}
	s.Greater(session.Snapshot().LastSuccess[id.String()], int64(500))
	session.Close()
	s.Len(store.writes, 1)
}

func (s *SessionSuite) TestFavoritesPublishCommittedOrderAndNotify() {
	favorite := launchable.Identity{ProviderID: "desktop", ItemID: "saved.desktop"}
	store := &preferenceSessionStore{
		blockingStore: &blockingStore{
			loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
			loads: map[launchable.Identity]Statistics{},
		},
		gatedPreferenceStore: newGatedPreferenceStore(),
	}
	store.loadResult = []launchable.Identity{favorite}
	changed := make(chan struct{}, 4)
	session := newSession(func() { changed <- struct{}{} },
		func(context.Context) (sessionStore, error) { return store, nil })
	s.NotNil(session.Favorites())
	s.False(session.Favorites().Known())
	<-store.gatedPreferenceStore.loadStarted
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
	close(store.loadRelease)
	session.Close()
	s.Equal(favorite, before.At(0))
	s.True(before.Contains(favorite))
}

func (s *SessionSuite) TestSetFavoriteRoutesAndPublishesOnlyCommittedChanges() {
	favorite := launchable.Identity{ProviderID: "desktop", ItemID: "saved.desktop"}
	other := launchable.Identity{ProviderID: "desktop", ItemID: "other.desktop"}
	store := &preferenceSessionStore{
		blockingStore: &blockingStore{
			loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
			loads: map[launchable.Identity]Statistics{},
		},
		gatedPreferenceStore: newGatedPreferenceStore(),
	}
	store.loadResult = []launchable.Identity{favorite}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	<-store.gatedPreferenceStore.loadStarted
	close(store.loadGate)
	s.Eventually(func() bool { return session.Favorites().Known() }, time.Second, time.Millisecond)
	close(store.loadRelease)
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
	store.gatedPreferenceStore.writeErr = errors.New("favorite save failed")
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
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: map[launchable.Identity]Statistics{
			later:   {Count: 3, LastSuccess: sql.NullInt64{Int64: math.MaxInt64, Valid: true}},
			earlier: {Count: 2, LastSuccess: sql.NullInt64{Int64: 400, Valid: true}},
			unknown: {Count: 1},
		},
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	<-store.loadStarted
	session.Success(later)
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
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}),
		loads: make(map[launchable.Identity]Statistics),
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	<-store.loadStarted
	before := time.Now().UnixMilli()
	session.Success(id)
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

func (s *SessionSuite) TestLoadFailureRetainsAndWritesSuccess() {
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	store := &failingLoadStore{loadStarted: make(chan struct{})}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	session.Success(id)
	session.Close()
	s.Equal(int64(1), session.Snapshot().Counts[id.String()])
	s.Contains(session.Snapshot().Warning, "unsaved")
	s.Equal(1, store.writes)
}

type failingLoadStore struct {
	loadStarted chan struct{}
	writes      int
}

func (f *failingLoadStore) Load(context.Context) (map[launchable.Identity]Statistics, error) {
	close(f.loadStarted)
	return nil, errors.New("load failed")
}

func (f *failingLoadStore) Increment(context.Context, SuccessEvent) error {
	f.writes++
	return nil
}
func (f *failingLoadStore) Close(context.Context) error { return nil }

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
	store := &failingPreferenceSessionStore{failingLoadStore: &failingLoadStore{loadStarted: make(chan struct{})}}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	session.Success(launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"})
	s.Eventually(func() bool { return session.Favorites().Err() != nil }, time.Second, time.Millisecond)
	session.Close()
	s.Contains(session.Snapshot().Warning, "Launch statistics could not be loaded")
	s.Contains(session.Snapshot().Warning, "Favorites could not be loaded")
}

func (s *SessionSuite) TestLegacySessionStoreKeepsFavoritesUnknown() {
	store := &blockingStore{
		loadStarted: make(chan struct{}), loadRelease: make(chan struct{}), loads: map[launchable.Identity]Statistics{},
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	s.False(session.Favorites().Known())
	<-store.loadStarted
	close(store.loadRelease)
	s.Eventually(func() bool { return session.Snapshot() != nil }, time.Second, time.Millisecond)
	session.Close()
	s.False(session.Favorites().Known())
}
