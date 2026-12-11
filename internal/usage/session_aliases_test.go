package usage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
)

type AliasSessionSuite struct{ suite.Suite }

func TestAliasSessionSuite(t *testing.T) { suite.Run(t, new(AliasSessionSuite)) }

func (s *AliasSessionSuite) TestCommittedAliasesRestartWithoutChangingCountsOrFavorites() {
	env := Environment{StateHome: s.T().TempDir()}
	owner := launchable.Identity{ProviderID: "desktop", ItemID: "unavailable.desktop"}
	first := NewSession(env, openTestPreferenceOpener(s.T(), env), nil)
	s.T().Cleanup(first.Close)
	s.Require().Eventually(func() bool { return first.Favorites().Known() && first.Aliases().Known() },
		time.Second, time.Millisecond)
	_, err := first.SetFavorite(owner, true)
	s.Require().NoError(err)
	s.Require().Eventually(func() bool { return first.Favorites().Contains(owner) }, time.Second, time.Millisecond)
	before := first.Aliases()
	id, err := first.SetAlias(owner, "  Straße ")
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := first.Aliases().Operation()
		return op.ID == id && !op.Pending
	}, time.Second, time.Millisecond)
	s.NoError(first.Aliases().Operation().Err)
	s.Empty(first.Snapshot().Counts)
	s.Empty(first.Snapshot().LastSuccess)
	s.Zero(before.Len())
	s.Equal([]launchable.Identity{owner}, snapshotOrder(first.Favorites()))
	first.Close()
	second := NewSession(env, openTestPreferenceOpener(s.T(), env), nil)
	s.T().Cleanup(second.Close)
	s.Require().Eventually(func() bool { return second.Aliases().Known() && second.Favorites().Known() },
		time.Second, time.Millisecond)
	loaded := second.Aliases()
	alias, ok := loaded.Get(owner)
	s.True(ok)
	s.Equal(Alias{Text: "straße", Key: "strasse"}, alias)
	s.True(second.Favorites().Contains(owner))
	_, err = second.RemoveAlias(owner)
	s.Require().NoError(err)
	s.Require().Eventually(func() bool { return second.Aliases().Len() == 0 }, time.Second, time.Millisecond)
	s.Equal(1, loaded.Len())
	s.True(second.Favorites().Contains(owner))
	second.Close()
	third := NewSession(env, openTestPreferenceOpener(s.T(), env), nil)
	s.T().Cleanup(third.Close)
	s.Require().Eventually(func() bool { return third.Aliases().Known() && third.Favorites().Known() },
		time.Second, time.Millisecond)
	s.Zero(third.Aliases().Len())
	s.Equal([]launchable.Identity{owner}, snapshotOrder(third.Favorites()))
	s.Empty(third.Snapshot().Counts)
}

type aliasFailureSessionStore struct {
	failingLoadStore *failingLoadStore
	*gatedAliasPreferenceStore
}

func (s *aliasFailureSessionStore) Load(ctx context.Context) (map[launchable.Identity]Statistics, error) {
	return s.failingLoadStore.Load(ctx)
}

func (s *aliasFailureSessionStore) Increment(ctx context.Context, event SuccessEvent) error {
	return s.failingLoadStore.Increment(ctx, event)
}

func (s *AliasSessionSuite) TestAliasLoadFailureKeepsFavoritesAndExistingHistoryWarning() {
	owner := launchable.Identity{ProviderID: "runix", ItemID: "settings"}
	g := newGatedAliasPreferenceStore(s.T())
	g.loadResult = []launchable.Identity{owner}
	g.aliasLoadErr = errors.New("alias read unavailable")
	store := &aliasFailureSessionStore{
		failingLoadStore:          &failingLoadStore{Store: g.Store, loadStarted: make(chan struct{})},
		gatedAliasPreferenceStore: g,
	}
	session := newSession(nil, func(context.Context) (sessionStore, error) { return store, nil })
	s.T().Cleanup(session.Close)
	close(g.loadGate)
	awaitPreference(s.T(), g.aliasLoadStarted)
	close(g.aliasLoadGate)
	s.Require().Eventually(func() bool {
		warning := session.Snapshot().Warning
		return session.Aliases().Err() != nil && warning != ""
	}, time.Second, time.Millisecond)
	s.Require().Eventually(func() bool {
		return session.Favorites().Known() && session.Favorites().Contains(owner)
	}, time.Second, time.Millisecond)
	s.Require().Eventually(func() bool {
		return containsAliasAndHistoryWarnings(session.Snapshot().Warning)
	}, time.Second, time.Millisecond)
	_, err := session.SetAlias(owner, "cfg")
	s.ErrorIs(err, ErrAliasesUnknown)
	session.Close()
	_, err = session.RemoveAlias(owner)
	s.ErrorIs(err, ErrClosed)
}

func containsAliasAndHistoryWarnings(warning string) bool {
	return strings.Contains(warning, "Aliases could not be loaded") &&
		strings.Contains(warning, "Launch statistics could not be loaded")
}

func (s *AliasSessionSuite) TestRetirePreferencesSerializesAndRejectsRetiredCommandOnly() {
	env := Environment{StateHome: s.T().TempDir()}
	session := NewSession(env, openTestPreferenceOpener(s.T(), env), nil)
	s.T().Cleanup(session.Close)
	s.Require().Eventually(func() bool {
		return session.Favorites().Known() && session.Aliases().Known()
	}, time.Second, time.Millisecond)
	command := launchable.Identity{ProviderID: "runix", ItemID: "shortcuts-group:gone"}
	started := make(chan struct{})
	release := make(chan struct{})
	result := make(chan retirementResult, 1)
	go func() {
		committed, err := session.RetirePreferences(context.Background(), command, func() (bool, error) {
			close(started)
			<-release
			return true, nil
		})
		result <- retirementResult{committed: committed, err: err}
	}()
	awaitPreference(s.T(), started)
	_, err := session.SetFavorite(command, true)
	s.ErrorIs(err, ErrPreferencesBusy)
	_, err = session.SetAlias(command, "blocked alias")
	s.ErrorIs(err, ErrPreferencesBusy)
	close(release)
	retirement := awaitPreference(s.T(), result)
	s.True(retirement.committed)
	s.NoError(retirement.err)
	_, err = session.SetFavorite(command, true)
	s.ErrorIs(err, ErrPreferencesRetired)
	_, err = session.SetAlias(command, "retired alias")
	s.ErrorIs(err, ErrPreferencesRetired)
	other := launchable.Identity{ProviderID: "desktop", ItemID: "unavailable.desktop"}
	_, err = session.SetFavorite(other, true)
	s.NoError(err, "other missing identities stay configurable")
}
