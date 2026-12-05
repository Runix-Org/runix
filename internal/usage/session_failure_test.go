package usage

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"runix/internal/launchable"
)

type stalledSessionStore struct {
	*Store
	started  chan struct{}
	release  chan struct{}
	writes   atomic.Int32
	closed   atomic.Bool
	writeErr error
}

func (f *stalledSessionStore) Load(context.Context) (map[launchable.Identity]Statistics, error) {
	return nil, nil
}

func (f *stalledSessionStore) Increment(ctx context.Context, event SuccessEvent) error {
	if f.writes.Add(1) == 1 {
		close(f.started)
	}
	select {
	case <-f.release:
		if f.writeErr != nil {
			return f.writeErr
		}
		return f.Store.Increment(ctx, event)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *stalledSessionStore) Close(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.closed.Store(true)
	return f.Store.Close(ctx)
}

func (s *SessionSuite) TestQueueSaturationRetainsSessionCountsWithoutReplay() {
	store := &stalledSessionStore{
		Store: openTestStore(s.T()), started: make(chan struct{}), release: make(chan struct{}),
	}
	session := newSessionAt(nil, func(context.Context) (sessionStore, error) { return store, nil },
		func() time.Time { return time.UnixMilli(1000) })
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	<-store.started
	for range sessionQueueSize + 1 {
		session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	}
	s.Contains(session.Snapshot().Warning, "unsaved")
	snapshot := session.Snapshot()
	s.Equal(int64(sessionQueueSize+2), snapshot.Counts[id.String()])
	s.InDelta(float64(sessionQueueSize+2), snapshot.Frecency[id.String()].Score, 1e-12)
	close(store.release)
	session.Close()
	s.Equal(int32(sessionQueueSize+1), store.writes.Load())
	s.True(store.closed.Load())
}

func (s *SessionSuite) TestWriteFailureIsNotReplayed() {
	store := &stalledSessionStore{
		Store:   openTestStore(s.T()),
		started: make(chan struct{}), release: make(chan struct{}),
		writeErr: errors.New("uncertain commit"),
	}
	close(store.release)
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	session.Close()
	snapshot := session.Snapshot()
	s.Equal(int32(1), store.writes.Load())
	s.Equal(int64(1), snapshot.Counts[id.String()])
	s.Equal(1.0, snapshot.Frecency[id.String()].Score)
	s.Contains(snapshot.Warning, "unsaved")
}

func (s *SessionSuite) TestOpenFailureKeepsSessionLaunches() {
	session := newSession(nil, func(context.Context) (sessionStore, error) {
		return nil, errors.New("cannot open history")
	})
	id := launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	session.Close()
	s.Equal(int64(1), session.Snapshot().Counts[id.String()])
	s.Contains(session.Snapshot().Warning, "unsaved")
}

func (s *SessionSuite) TestPreferencesRemainAvailableWhenStateOpenFails() {
	env := Environment{StateHome: s.T().TempDir()}
	openPreferences := openTestPreferenceOpener(s.T(), env)
	session := newSessionWorkers(nil, func(context.Context) (sessionStore, error) {
		return nil, errors.New("cannot open history")
	}, openPreferences)
	defer session.Close()
	s.Require().Eventually(func() bool { return session.Favorites().Known() && session.Aliases().Known() },
		time.Second, time.Millisecond)
	favorite := launchable.Identity{ProviderID: "desktop", ItemID: "portable.desktop"}
	_, err := session.SetFavorite(favorite, true)
	s.Require().NoError(err)
	s.Require().Eventually(func() bool { return session.Favorites().Contains(favorite) }, time.Second, time.Millisecond)
	s.Require().Eventually(func() bool {
		return strings.Contains(session.Snapshot().Warning, "Launch statistics could not be opened")
	}, time.Second, time.Millisecond)
}

func (s *SessionSuite) TestShutdownCancelsActiveWriteAndClosesAfterJoin() {
	store := &stalledSessionStore{
		Store: openTestStore(s.T()), started: make(chan struct{}), release: make(chan struct{}),
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	session.Success(launchable.Activation{Target: launchable.Target{
		Identity: launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"},
	}})
	<-store.started
	session.Success(launchable.Activation{Target: launchable.Target{
		Identity: launchable.Identity{ProviderID: "desktop", ItemID: "other.desktop"},
	}})
	start := time.Now()
	session.Close()
	s.Less(time.Since(start), 2500*time.Millisecond)
	s.True(store.closed.Load())
	s.Contains(session.Snapshot().Warning, "unsaved")
}
