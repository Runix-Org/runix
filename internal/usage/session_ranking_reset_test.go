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

type SessionRankingResetSuite struct{ suite.Suite }

func TestSessionRankingResetSuite(t *testing.T) { suite.Run(t, new(SessionRankingResetSuite)) }

type gatedRankingStore struct {
	*Store
	started chan struct{}
	release chan struct{}
	failure error
}

func (g *gatedRankingStore) ResetRanking(ctx context.Context, id launchable.Identity,
	nowMS int64,
) (RankingResetResult, error) {
	close(g.started)
	select {
	case <-g.release:
	case <-ctx.Done():
		return RankingResetResult{}, ctx.Err()
	}
	if g.failure != nil {
		return RankingResetResult{}, g.failure
	}
	return g.Store.ResetRanking(ctx, id, nowMS)
}

func (s *SessionRankingResetSuite) waitReset(session *Session) {
	s.T().Helper()
	s.Require().Eventually(func() bool { return !session.RankingReset().Operation().Pending },
		time.Second, time.Millisecond)
}

func resetActivation(session *Session, id launchable.Identity, revision uint64) launchable.Activation {
	key, _ := querykey.Prepare("editor")
	return launchable.Activation{Target: launchable.Target{Identity: id}, Query: launchable.QueryContext{
		Key: key, QueryRevision: 1, ProjectionRevision: 1, EventRevision: revision, RelevanceClass: 4,
	}}
}

func (s *SessionRankingResetSuite) TestCommittedBarrierCountsLateSuccessWithoutRelearning() {
	for _, global := range []bool{false, true} {
		s.Run(map[bool]string{false: "item", true: "global"}[global], func() {
			ctx := context.Background()
			env := Environment{StateHome: s.T().TempDir()}
			store, err := Open(ctx, env)
			s.Require().NoError(err)
			chosen := launchable.Identity{ProviderID: "desktop", ItemID: "editor.desktop"}
			other := launchable.Identity{ProviderID: "shortcut", ItemID: "unavailable"}
			now := time.Now().UnixMilli()
			key, _ := querykey.Prepare("editor")
			for _, id := range []launchable.Identity{chosen, other} {
				s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: now}))
				_, err = store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: id, TimeMS: now})
				s.Require().NoError(err)
			}
			session := newSessionAt(nil, func(context.Context) (sessionStore, error) { return store, nil },
				func() time.Time { return time.UnixMilli(now) })
			defer session.Close()
			s.Require().Eventually(func() bool { return session.RankingReset().Known() }, time.Second, time.Millisecond)
			oldRevision := session.NextLearningRevision()
			target := chosen
			if global {
				target = launchable.Identity{}
			}
			_, err = session.ResetRanking(target)
			s.Require().NoError(err)
			s.waitReset(session)
			s.Require().NoError(session.RankingReset().Operation().Err)
			s.Equal(uint64(1), session.RankingReset().Revision())
			session.Success(resetActivation(session, chosen, oldRevision))
			s.Equal(int64(2), session.Snapshot().Counts[chosen.String()])
			s.Zero(session.Snapshot().Frecency[chosen.String()].Score)
			_, found := session.QueryPreferences().Lookup(key, chosen)
			s.False(found)
			if global {
				s.Zero(session.Snapshot().Frecency[other.String()].Score)
			} else {
				s.Equal(1.0, session.Snapshot().Frecency[other.String()].Score)
			}
			session.Success(resetActivation(session, chosen, session.NextLearningRevision()))
			s.Require().Eventually(func() bool {
				value, ok := session.QueryPreferences().Lookup(key, chosen)
				return ok && value.Strength == 1
			}, time.Second, time.Millisecond)
			s.Equal(1.0, session.Snapshot().Frecency[chosen.String()].Score)
			session.Close()
			reopened, err := Open(ctx, env)
			s.Require().NoError(err)
			defer func() { s.NoError(reopened.Close(ctx)) }()
			statistics, err := reopened.Load(ctx)
			s.Require().NoError(err)
			s.Equal(int64(3), statistics[chosen].Count)
			s.Equal(now, statistics[chosen].LastSuccess.Int64)
			s.Equal(1.0, statistics[chosen].Frecency.Score)
			preferences, err := reopened.LoadQueryPreferences(ctx, now)
			s.Require().NoError(err)
			value, ok := preferences.Lookup(key, chosen)
			s.True(ok)
			s.Equal(1.0, value.Strength)
		})
	}
}

func (s *SessionRankingResetSuite) TestPendingResetOrdersOldAndNewSuccessAndFailedCommit() {
	for _, fail := range []bool{false, true} {
		s.Run(map[bool]string{false: "commit", true: "failure"}[fail], func() {
			ctx := context.Background()
			env := Environment{StateHome: s.T().TempDir()}
			store, err := Open(ctx, env)
			s.Require().NoError(err)
			id := launchable.Identity{ProviderID: "runix", ItemID: "settings"}
			now := time.Now().UnixMilli()
			s.Require().NoError(store.Increment(ctx, SuccessEvent{Identity: id, UnixMS: now}))
			gated := &gatedRankingStore{Store: store, started: make(chan struct{}), release: make(chan struct{})}
			if fail {
				gated.failure = errors.New("state database is read-only")
			}
			session := newSessionAt(nil, func(context.Context) (sessionStore, error) { return gated, nil },
				func() time.Time { return time.UnixMilli(now) })
			defer session.Close()
			s.Require().Eventually(func() bool { return session.RankingReset().Known() }, time.Second, time.Millisecond)
			old := session.NextLearningRevision()
			_, err = session.ResetRanking(id)
			s.Require().NoError(err)
			<-gated.started
			_, err = session.ResetRanking(launchable.Identity{})
			s.ErrorIs(err, ErrRankingBusy)
			session.Success(resetActivation(session, id, old))
			session.Success(resetActivation(session, id, session.NextLearningRevision()))
			close(gated.release)
			s.waitReset(session)
			wantScore := 1.0
			if fail {
				wantScore = 3
				s.Error(session.RankingReset().Operation().Err)
				s.Zero(session.RankingReset().Revision())
			} else {
				s.NoError(session.RankingReset().Operation().Err)
			}
			s.Equal(wantScore, session.Snapshot().Frecency[id.String()].Score)
			key, _ := querykey.Prepare("editor")
			wantStrength := 1.0
			if fail {
				wantStrength = 2
			}
			s.Require().Eventually(func() bool {
				view := session.QueryPreferences()
				value, ok := view.Lookup(key, id)
				return !view.Operation().Pending && ok && value.Strength == wantStrength
			}, time.Second, time.Millisecond)
			session.Close()
			reopened, err := Open(ctx, env)
			s.Require().NoError(err)
			defer func() { s.NoError(reopened.Close(ctx)) }()
			statistics, err := reopened.Load(ctx)
			s.Require().NoError(err)
			s.Equal(int64(3), statistics[id].Count)
			s.Equal(wantScore, statistics[id].Frecency.Score)
			preferences, err := reopened.LoadQueryPreferences(ctx, now)
			s.Require().NoError(err)
			value, ok := preferences.Lookup(key, id)
			s.True(ok)
			s.Equal(wantStrength, value.Strength)
		})
	}
}

func (s *SessionRankingResetSuite) TestUnknownInitialStateRejectsResetWithoutBlockingUsage() {
	started, release := make(chan struct{}), make(chan struct{})
	env := Environment{StateHome: s.T().TempDir()}
	session := newSession(nil, func(ctx context.Context) (sessionStore, error) {
		close(started)
		<-release
		return Open(ctx, env)
	})
	defer session.Close()
	<-started
	_, err := session.ResetRanking(launchable.Identity{})
	s.ErrorIs(err, ErrRankingUnknown)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "startup"}
	session.Success(launchable.Activation{Target: launchable.Target{Identity: id}})
	s.Equal(int64(1), session.Snapshot().Counts[id.String()])
	close(release)
	s.Require().Eventually(func() bool { return session.RankingReset().Known() }, time.Second, time.Millisecond)
	_, err = session.ResetRanking(id)
	s.Require().NoError(err)
	s.waitReset(session)
	s.Zero(session.Snapshot().Frecency[id.String()].Score)
	session.Close()
	store, err := Open(context.Background(), env)
	s.Require().NoError(err)
	defer func() { s.NoError(store.Close(context.Background())) }()
	statistics, err := store.Load(context.Background())
	s.Require().NoError(err)
	s.Equal(int64(1), statistics[id].Count)
	s.Zero(statistics[id].Frecency.Score)
}
