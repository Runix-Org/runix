package usage

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
)

type aliasCall struct {
	identity launchable.Identity
	text     string
	remove   bool
}

type aliasResult struct {
	records map[launchable.Identity]Alias
	err     error
}

type gatedAliasPreferenceStore struct {
	*gatedPreferenceStore
	aliasLoadStarted chan struct{}
	aliasLoadGate    chan struct{}
	aliasInitial     map[launchable.Identity]Alias
	aliasLoadErr     error
	aliasCalls       chan aliasCall
	aliasResults     chan aliasResult
	commitOnCancel   bool
	committed        map[launchable.Identity]Alias
}

func newGatedAliasPreferenceStore(t *testing.T) *gatedAliasPreferenceStore {
	return &gatedAliasPreferenceStore{
		gatedPreferenceStore: newGatedPreferenceStore(t),
		aliasLoadStarted:     make(chan struct{}), aliasLoadGate: make(chan struct{}),
		aliasCalls: make(chan aliasCall, 1), aliasResults: make(chan aliasResult, 1),
	}
}

func (g *gatedAliasPreferenceStore) LoadAliases(ctx context.Context) (map[launchable.Identity]Alias, error) {
	close(g.aliasLoadStarted)
	select {
	case <-g.aliasLoadGate:
		return maps.Clone(g.aliasInitial), g.aliasLoadErr
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (g *gatedAliasPreferenceStore) SetAlias(
	ctx context.Context, id launchable.Identity, text string,
) (map[launchable.Identity]Alias, error) {
	return g.mutateAlias(ctx, aliasCall{identity: id, text: text})
}

func (g *gatedAliasPreferenceStore) RemoveAlias(
	ctx context.Context, id launchable.Identity,
) (map[launchable.Identity]Alias, error) {
	return g.mutateAlias(ctx, aliasCall{identity: id, remove: true})
}

func (g *gatedAliasPreferenceStore) mutateAlias(
	ctx context.Context, call aliasCall,
) (map[launchable.Identity]Alias, error) {
	g.aliasCalls <- call
	if g.commitOnCancel {
		// Simulate a completed transaction whose success returns after cancellation wins scheduling.
		<-ctx.Done()
		return g.committed, nil
	}
	select {
	case result := <-g.aliasResults:
		return result.records, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type AliasPreferencesSuite struct{ suite.Suite }

func TestAliasPreferencesSuite(t *testing.T) { suite.Run(t, new(AliasPreferencesSuite)) }

func (s *AliasPreferencesSuite) start(g *gatedAliasPreferenceStore) *Preferences {
	p := newPreferences(g, nil)
	s.T().Cleanup(func() { s.NoError(p.Close(context.Background())) })
	close(g.loadGate)
	awaitPreference(s.T(), g.aliasLoadStarted)
	return p
}

func (s *AliasPreferencesSuite) known(g *gatedAliasPreferenceStore) *Preferences {
	p := s.start(g)
	close(g.aliasLoadGate)
	s.Require().Eventually(func() bool { return p.Aliases().Known() }, time.Second, time.Millisecond)
	return p
}

func (s *AliasPreferencesSuite) terminal(p *Preferences, id uint64) *AliasSnapshot {
	s.T().Helper()
	s.Require().Eventually(func() bool {
		op := p.Aliases().Operation()
		return op.ID == id && !op.Pending
	}, time.Second, time.Millisecond)
	return p.Aliases()
}

func (s *AliasPreferencesSuite) TestUnknownAndFailedAliasLoadKeepFavoritesUsable() {
	favorite := launchable.Identity{ProviderID: "desktop", ItemID: "saved"}
	other := launchable.Identity{ProviderID: "runix", ItemID: "settings"}
	g := newGatedAliasPreferenceStore(s.T())
	g.loadResult = []launchable.Identity{favorite}
	g.aliasLoadErr = errors.New("alias read failed")
	p := s.start(g)
	s.True(p.Snapshot().Known())
	s.True(p.Snapshot().Contains(favorite))
	_, err := p.SetAlias(other, "cfg")
	s.ErrorIs(err, ErrAliasesUnknown)
	close(g.aliasLoadGate)
	s.Require().Eventually(func() bool { return p.Aliases().Err() != nil }, time.Second, time.Millisecond)
	s.False(p.Aliases().Known())
	s.ErrorIs(p.Aliases().Err(), g.aliasLoadErr)
	_, err = p.RemoveAlias(other)
	s.ErrorIs(err, ErrAliasesUnknown)
	g.writeResult = []launchable.Identity{favorite, other}
	close(g.writeGate)
	_, err = p.Set(other, true)
	s.Require().NoError(err)
	s.Require().Eventually(func() bool { return p.Snapshot().Contains(other) }, time.Second, time.Millisecond)
	s.ErrorIs(p.Aliases().Err(), g.aliasLoadErr)
	select {
	case call := <-g.aliasCalls:
		s.Fail("alias write issued while load was unknown", call)
	default:
	}
}

func (s *AliasPreferencesSuite) TestPendingFailureAndCommitPreserveImmutablePriorAliases() {
	owner := launchable.Identity{ProviderID: "desktop", ItemID: "same"}
	other := launchable.Identity{ProviderID: "shortcut", ItemID: "same"}
	g := newGatedAliasPreferenceStore(s.T())
	g.aliasInitial = map[launchable.Identity]Alias{owner: {Text: "old", Key: "old"}}
	g.loadResult = []launchable.Identity{owner}
	p := s.known(g)
	before := p.Aliases()
	id, err := p.SetAlias(owner, " New  Alias ")
	s.Require().NoError(err)
	call := awaitPreference(s.T(), g.aliasCalls)
	s.Equal(aliasCall{identity: owner, text: "new alias"}, call)
	pending := p.Aliases()
	alias, ok := pending.Get(owner)
	s.True(ok)
	s.Equal("old", alias.Text)
	s.True(pending.Operation().Pending)
	s.Equal(id, pending.Operation().ID)
	_, err = p.RemoveAlias(owner)
	s.ErrorIs(err, ErrPreferencesBusy)
	_, err = p.Set(other, true)
	s.ErrorIs(err, ErrPreferencesBusy)
	conflict := &AliasConflictError{Identity: other, Alias: Alias{Text: "new alias", Key: "new alias"}}
	g.aliasResults <- aliasResult{records: map[launchable.Identity]Alias{}, err: conflict}
	failed := s.terminal(p, id)
	s.ErrorIs(failed.Operation().Err, conflict)
	alias, ok = failed.Get(owner)
	s.True(ok)
	s.Equal("old", alias.Text)
	nextID, err := p.SetAlias(owner, "new alias")
	s.Require().NoError(err)
	s.Greater(nextID, id)
	awaitPreference(s.T(), g.aliasCalls)
	refreshed := map[launchable.Identity]Alias{
		owner: {Text: "new alias", Key: "new alias"}, other: {Text: "other", Key: "other"},
	}
	g.aliasResults <- aliasResult{records: refreshed}
	committed := s.terminal(p, nextID)
	s.NoError(committed.Err())
	s.Equal(2, committed.Len())
	entry, ok := committed.LookupKey("new alias")
	s.True(ok)
	s.Equal(owner, entry.Identity)
	refreshed[owner] = Alias{Text: "changed externally", Key: "changed externally"}
	entry.Alias.Text = "changed copy"
	alias, ok = committed.Get(owner)
	s.True(ok)
	s.Equal("new alias", alias.Text)
	for _, prior := range []*AliasSnapshot{before, pending, failed} {
		alias, ok = prior.Get(owner)
		s.True(ok)
		s.Equal("old", alias.Text)
		s.Equal(1, prior.Len())
	}
	s.Equal([]launchable.Identity{owner}, snapshotOrder(p.Snapshot()))
}

func (s *AliasPreferencesSuite) TestFavoriteLoadFailureDoesNotDisableAliases() {
	owner := launchable.Identity{ProviderID: "runix", ItemID: "settings"}
	g := newGatedAliasPreferenceStore(s.T())
	g.loadErr = errors.New("favorites read failed")
	p := s.known(g)
	id, err := p.SetAlias(owner, "settings")
	s.Require().NoError(err)
	awaitPreference(s.T(), g.aliasCalls)
	g.aliasResults <- aliasResult{records: map[launchable.Identity]Alias{owner: {Text: "settings", Key: "settings"}}}
	committed := s.terminal(p, id)
	s.Equal(1, committed.Len())
	s.False(p.Snapshot().Known())
	s.ErrorIs(p.Snapshot().Err(), g.loadErr)
}

func (s *AliasPreferencesSuite) TestRemovePublishesOnlyAfterCommitAndKeepsPriorSnapshot() {
	owner := launchable.Identity{ProviderID: "gone", ItemID: "retained"}
	g := newGatedAliasPreferenceStore(s.T())
	g.aliasInitial = map[launchable.Identity]Alias{owner: {Text: "reserved", Key: "reserved"}}
	p := s.known(g)
	before := p.Aliases()
	id, err := p.RemoveAlias(owner)
	s.Require().NoError(err)
	s.True(awaitPreference(s.T(), g.aliasCalls).remove)
	s.Equal(1, p.Aliases().Len())
	g.aliasResults <- aliasResult{}
	s.Zero(s.terminal(p, id).Len())
	s.Equal(1, before.Len())
	s.Equal(owner, before.At(0).Identity)
}

func (s *AliasPreferencesSuite) TestShutdownRetainsCanceledOperationOrPublishesWinningCommit() {
	for _, committed := range []bool{false, true} {
		s.Run(map[bool]string{false: "canceled", true: "committed"}[committed], func() {
			owner := launchable.Identity{ProviderID: "desktop", ItemID: "saved"}
			g := newGatedAliasPreferenceStore(s.T())
			g.aliasInitial = map[launchable.Identity]Alias{owner: {Text: "old", Key: "old"}}
			g.commitOnCancel = committed
			g.committed = map[launchable.Identity]Alias{owner: {Text: "new", Key: "new"}}
			p := s.known(g)
			id, err := p.SetAlias(owner, "new")
			s.Require().NoError(err)
			awaitPreference(s.T(), g.aliasCalls)
			s.Require().NoError(p.Close(context.Background()))
			terminal := p.Aliases()
			s.Equal(id, terminal.Operation().ID)
			s.False(terminal.Operation().Pending)
			alias, ok := terminal.Get(owner)
			s.True(ok)
			if committed {
				s.NoError(terminal.Operation().Err)
				s.Equal("new", alias.Text)
			} else {
				s.ErrorIs(terminal.Operation().Err, context.Canceled)
				s.Equal("old", alias.Text)
			}
			_, err = p.SetAlias(owner, "later")
			s.ErrorIs(err, ErrClosed)
		})
	}
}

func (s *AliasPreferencesSuite) TestQueuedAliasKeepsItsTerminalIdentityWhenCloseTimesOut() {
	owner := launchable.Identity{ProviderID: "desktop", ItemID: "saved"}
	g := newGatedAliasPreferenceStore(s.T())
	g.aliasInitial = map[launchable.Identity]Alias{owner: {Text: "old", Key: "old"}}
	ready := make(chan struct{})
	loaded := make(chan struct{})
	release := make(chan struct{})
	var p *Preferences
	p = newPreferences(g, func() {
		<-ready
		snapshot := p.Aliases()
		if snapshot.Known() && snapshot.Operation().ID == 0 {
			close(loaded)
			<-release
		}
	})
	close(ready)
	close(g.loadGate)
	close(g.aliasLoadGate)
	s.T().Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		s.NoError(p.Close(context.Background()))
	})
	awaitPreference(s.T(), loaded)
	id, err := p.SetAlias(owner, "queued")
	s.Require().NoError(err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.ErrorIs(p.Close(ctx), context.Canceled)
	close(release)
	s.Require().NoError(p.Close(context.Background()))
	terminal := p.Aliases()
	s.Equal(id, terminal.Operation().ID)
	s.Equal(owner, terminal.Operation().Identity)
	s.False(terminal.Operation().Pending)
	s.ErrorIs(terminal.Operation().Err, context.Canceled)
	alias, ok := terminal.Get(owner)
	s.True(ok)
	s.Equal("old", alias.Text)
}
