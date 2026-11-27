package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/frecency"
	"runix/internal/launchable"
	"runix/internal/querykey"
)

type SessionLearningSuite struct{ suite.Suite }

func TestSessionLearningSuite(t *testing.T) { suite.Run(t, new(SessionLearningSuite)) }

type sessionLearningFake struct {
	loadErr      error
	loaded       map[launchable.Identity]Statistics
	deleteCalled chan launchable.Identity
	closed       chan struct{}
}

func (f *sessionLearningFake) Load(context.Context) (map[launchable.Identity]Statistics, error) {
	return f.loaded, nil
}

func (*sessionLearningFake) Increment(context.Context, SuccessEvent) error { return nil }

func (f *sessionLearningFake) Close(context.Context) error {
	close(f.closed)
	return nil
}

func (f *sessionLearningFake) LoadQueryPreferences(context.Context, int64) (*QueryPreferences, error) {
	return &QueryPreferences{}, f.loadErr
}

func (f *sessionLearningFake) SelectQueryPreference(context.Context, QuerySelection) (*QueryPreferences, error) {
	return &QueryPreferences{}, nil
}

func (f *sessionLearningFake) DeleteQueryPreferences(
	_ context.Context, id launchable.Identity,
) (*QueryPreferences, error) {
	if f.deleteCalled != nil {
		f.deleteCalled <- id
	}
	return &QueryPreferences{}, nil
}

func (f *sessionLearningFake) ClearQueryPreferences(context.Context) (*QueryPreferences, error) {
	return &QueryPreferences{}, nil
}

type queuedSessionLearningFake struct {
	*sessionLearningFake
	firstStarted  chan struct{}
	firstRelease  chan struct{}
	secondStarted chan struct{}
	secondRelease chan struct{}
	selectCalls   int
}

func (f *queuedSessionLearningFake) SelectQueryPreference(
	ctx context.Context, _ QuerySelection,
) (*QueryPreferences, error) {
	f.selectCalls++
	if f.selectCalls == 1 {
		close(f.firstStarted)
		select {
		case <-f.firstRelease:
			return nil, errors.New("first write failed")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	close(f.secondStarted)
	select {
	case <-f.secondRelease:
		return nil, errors.New("second write failed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *SessionLearningSuite) TestEarlyPermanentDeletesQueueInAdmissionOrder() {
	identities := []launchable.Identity{
		{ProviderID: "shortcut", ItemID: "removed-a"},
		{ProviderID: "shortcut", ItemID: "removed-b"},
	}
	store := &sessionLearningFake{
		deleteCalled: make(chan launchable.Identity, len(identities)), closed: make(chan struct{}),
	}
	openStarted, openRelease := make(chan struct{}), make(chan struct{})
	session := newSession(nil, func(context.Context) (sessionStore, error) {
		close(openStarted)
		<-openRelease
		return store, nil
	})
	<-openStarted
	type accepted struct {
		id       uint64
		identity launchable.Identity
	}
	results := make(chan accepted, len(identities))
	var workers sync.WaitGroup
	for _, identity := range identities {
		identity := identity
		workers.Add(1)
		go func() {
			defer workers.Done()
			id, err := session.ForgetQueryPreferences(identity)
			if err != nil {
				results <- accepted{}
				return
			}
			results <- accepted{id: id, identity: identity}
		}()
	}
	workers.Wait()
	close(results)
	ordered := make([]accepted, 0, len(identities))
	for result := range results {
		ordered = append(ordered, result)
	}
	s.Require().Len(ordered, len(identities))
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].id < ordered[j].id })
	close(openRelease)
	for _, result := range ordered {
		s.Equal(result.identity, <-store.deleteCalled)
	}
	session.Close()
	<-store.closed
	s.Equal(ordered[len(ordered)-1].id, session.QueryPreferences().Operation().ID)
}

func (s *SessionLearningSuite) TestDeleteAdmissionFailureKeepsActionableWarning() {
	openStarted, openRelease := make(chan struct{}), make(chan struct{})
	store := &sessionLearningFake{closed: make(chan struct{})}
	session := newSession(nil, func(context.Context) (sessionStore, error) {
		close(openStarted)
		<-openRelease
		return store, nil
	})
	<-openStarted
	session.setWarning("Launch statistics remain unsaved.", nil)
	for i := range sessionLearningDeleteQueueSize {
		_, err := session.ForgetQueryPreferences(launchable.Identity{
			ProviderID: "shortcut", ItemID: fmt.Sprintf("removed-%d", i),
		})
		s.Require().NoError(err)
	}
	_, err := session.ForgetQueryPreferences(launchable.Identity{ProviderID: "shortcut", ItemID: "overflow"})
	s.ErrorIs(err, ErrLearningBusy)
	s.Contains(session.Snapshot().Warning, "Launch statistics remain unsaved.")
	s.Contains(session.Snapshot().Warning, "Query preferences could not be cleared")
	session.Success(launchable.Activation{Target: launchable.Target{
		Identity: launchable.Identity{ProviderID: "desktop", ItemID: "local"},
	}})
	s.Contains(session.Snapshot().Warning, "Query preferences could not be cleared")
	close(openRelease)
	session.Close()
	<-store.closed
	s.Contains(session.Snapshot().Warning, "Query preferences could not be cleared")
}

func (s *SessionLearningSuite) TestLearningLoadFailureKeepsHistoryAvailable() {
	identity := launchable.Identity{ProviderID: "desktop", ItemID: "kept"}
	store := &sessionLearningFake{
		loadErr: errors.New("learning unavailable"),
		loaded: map[launchable.Identity]Statistics{
			identity: {
				Count: 9, LastSuccess: sql.NullInt64{Int64: 10, Valid: true},
				Frecency: frecency.Value{Score: 2, ReferenceMS: 10},
			},
		},
		closed: make(chan struct{}),
	}
	session := newSessionAt(nil, func(context.Context) (sessionStore, error) { return store, nil }, time.Now)
	session.Success(launchable.Activation{Target: launchable.Target{
		Identity: launchable.Identity{ProviderID: "desktop", ItemID: "local"},
	}})
	s.Eventually(func() bool {
		return session.Snapshot().Counts[identity.String()] == 9
	}, time.Second, time.Millisecond)
	s.Eventually(func() bool {
		return !session.QueryPreferences().Known() && session.QueryPreferences().Err() != nil
	}, time.Second, time.Millisecond)
	s.Contains(session.Snapshot().Warning, "Query preferences could not be loaded")
	s.Equal(int64(9), session.Snapshot().Counts[identity.String()])
	session.Close()
	<-store.closed
}

func (s *SessionLearningSuite) TestEarlierWriteFailureWarnsWhileLaterWriteIsPending() {
	store := &queuedSessionLearningFake{
		sessionLearningFake: &sessionLearningFake{closed: make(chan struct{})},
		firstStarted:        make(chan struct{}), firstRelease: make(chan struct{}),
		secondStarted: make(chan struct{}), secondRelease: make(chan struct{}),
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	key, ok := querykey.Prepare("editor")
	s.Require().True(ok)
	s.Eventually(func() bool { return session.QueryPreferences().Known() }, time.Second, time.Millisecond)
	identity := launchable.Identity{ProviderID: "desktop", ItemID: "entry"}
	_, err := session.LearnQuery(QuerySelection{Key: key, Identity: identity, TimeMS: -500})
	s.Require().NoError(err)
	<-store.firstStarted
	_, err = session.LearnQuery(QuerySelection{Key: key, Identity: identity, TimeMS: -400})
	s.Require().NoError(err)
	close(store.firstRelease)
	<-store.secondStarted
	s.Eventually(func() bool {
		snapshot := session.QueryPreferences()
		return snapshot.Operation().Pending && snapshot.Err() != nil &&
			strings.Contains(session.Snapshot().Warning, "Query preferences could not be saved")
	}, time.Second, time.Millisecond)
	session.Close()
	<-store.closed
}
