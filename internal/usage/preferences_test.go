package usage

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
)

type preferenceCall struct {
	id     launchable.Identity
	pinned bool
}

type gatedPreferenceStore struct {
	*Store
	*PreferenceStore
	loadStarted chan struct{}
	loadGate    chan struct{}
	loadResult  []launchable.Identity
	loadErr     error
	loadOnce    sync.Once
	writeStart  chan preferenceCall
	writeGate   chan struct{}
	writeResult []launchable.Identity
	writeErr    error
}

func newGatedPreferenceStore(t *testing.T) *gatedPreferenceStore {
	return &gatedPreferenceStore{
		Store:           openTestStore(t),
		PreferenceStore: openTestPreferences(t, Environment{StateHome: t.TempDir()}),
		loadStarted:     make(chan struct{}), loadGate: make(chan struct{}),
		writeStart: make(chan preferenceCall, 1), writeGate: make(chan struct{}),
	}
}

func (s *gatedPreferenceStore) LoadFavorites(ctx context.Context) ([]launchable.Identity, error) {
	firstLoad := false
	s.loadOnce.Do(func() { firstLoad = true })
	if !firstLoad {
		return s.PreferenceStore.LoadFavorites(ctx)
	}
	close(s.loadStarted)
	select {
	case <-s.loadGate:
		return append([]launchable.Identity(nil), s.loadResult...), s.loadErr
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *gatedPreferenceStore) SetFavorite(
	ctx context.Context, id launchable.Identity, pinned bool,
) ([]launchable.Identity, error) {
	s.writeStart <- preferenceCall{id: id, pinned: pinned}
	select {
	case <-s.writeGate:
		return append([]launchable.Identity(nil), s.writeResult...), s.writeErr
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type PreferencesSuite struct{ suite.Suite }

func TestPreferencesSuite(t *testing.T) { suite.Run(t, new(PreferencesSuite)) }

func awaitPreference[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for preference worker")
		var zero T
		return zero
	}
}

func (s *PreferencesSuite) close(p *Preferences) {
	s.T().Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.Require().NoError(p.Close(ctx))
}

func (s *PreferencesSuite) changed() chan struct{} {
	return make(chan struct{}, 4)
}

func (s *PreferencesSuite) newPreferences(store *gatedPreferenceStore, changed chan struct{}) *Preferences {
	p := newPreferences(store, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	s.T().Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := p.Close(ctx); err != nil {
			s.T().Errorf("closing preferences: %v", err)
		}
	})
	return p
}

func (s *PreferencesSuite) startKnown(
	store *gatedPreferenceStore, order []launchable.Identity,
) (*Preferences, chan struct{}) {
	s.T().Helper()
	store.loadResult = append([]launchable.Identity(nil), order...)
	changed := s.changed()
	p := s.newPreferences(store, changed)
	awaitPreference(s.T(), store.loadStarted)
	close(store.loadGate)
	s.Require().Eventually(func() bool { return p.Snapshot().Known() && p.Aliases().Known() },
		time.Second, time.Millisecond)
	return p, changed
}

func (s *PreferencesSuite) TestInitialUnknownRejectsMutationWithoutOverwritingSavedPins() {
	store := newGatedPreferenceStore(s.T())
	changed := s.changed()
	p := s.newPreferences(store, changed)
	awaitPreference(s.T(), store.loadStarted)
	id := launchable.Identity{ProviderID: "desktop", ItemID: "new"}
	operation, err := p.Set(id, true)
	s.Zero(operation)
	s.ErrorIs(err, ErrPreferencesUnknown)
	select {
	case call := <-store.writeStart:
		s.Fail("write issued before initial load", call)
	default:
	}
	store.loadResult = []launchable.Identity{{ProviderID: "desktop", ItemID: "saved"}}
	close(store.loadGate)
	awaitPreference(s.T(), changed)
	s.Equal("saved", p.Snapshot().At(0).ItemID)
	s.close(p)
}

func (s *PreferencesSuite) TestLoadFailureStaysExplicitlyUnknownAndNeverWrites() {
	store := newGatedPreferenceStore(s.T())
	store.loadErr = errors.New("load failed")
	changed := s.changed()
	p := s.newPreferences(store, changed)
	awaitPreference(s.T(), store.loadStarted)
	close(store.loadGate)
	awaitPreference(s.T(), changed)
	s.False(p.Snapshot().Known())
	s.ErrorIs(p.Snapshot().Err(), store.loadErr)
	_, err := p.Set(launchable.Identity{ProviderID: "desktop", ItemID: "saved"}, false)
	s.ErrorIs(err, ErrPreferencesUnknown)
	select {
	case call := <-store.writeStart:
		s.Fail("write issued after failed load", call)
	default:
	}
	s.close(p)
}

func (s *PreferencesSuite) TestPendingOperationKeepsCommittedSequenceAndRejectsOtherWrites() {
	first := launchable.Identity{ProviderID: "desktop", ItemID: "first"}
	second := launchable.Identity{ProviderID: "links", ItemID: "second"}
	store := newGatedPreferenceStore(s.T())
	p, changed := s.startKnown(store, []launchable.Identity{first})
	id, err := p.Set(second, true)
	s.Require().NoError(err)
	awaitPreference(s.T(), changed)
	call := awaitPreference(s.T(), store.writeStart)
	s.Equal(preferenceCall{id: second, pinned: true}, call)
	before := p.Snapshot()
	s.Equal([]launchable.Identity{first}, snapshotOrder(before))
	s.True(before.Operation().Pending)
	s.Equal(id, before.Operation().ID)
	for _, candidate := range []launchable.Identity{second, first} {
		_, err = p.Set(candidate, !before.Contains(candidate))
		s.ErrorIs(err, ErrPreferencesBusy)
	}
	s.Equal([]launchable.Identity{first}, snapshotOrder(p.Snapshot()))
	store.writeResult = []launchable.Identity{first, second}
	close(store.writeGate)
	s.Require().Eventually(func() bool { return !p.Snapshot().Operation().Pending }, time.Second, time.Millisecond)
	s.close(p)
}

func (s *PreferencesSuite) TestFailedMutationRetainsOrderAndOperationIdentity() {
	first := launchable.Identity{ProviderID: "desktop", ItemID: "saved"}
	requested := launchable.Identity{ProviderID: "links", ItemID: "requested"}
	store := newGatedPreferenceStore(s.T())
	p, changed := s.startKnown(store, []launchable.Identity{first})
	old := p.Snapshot()
	store.writeErr = errors.New("commit failed")
	op, err := p.Set(requested, true)
	s.Require().NoError(err)
	awaitPreference(s.T(), changed)
	close(store.writeGate)
	s.Require().Eventually(func() bool { return !p.Snapshot().Operation().Pending }, time.Second, time.Millisecond)
	now := p.Snapshot()
	s.False(now.Operation().Pending)
	s.Equal(op, now.Operation().ID)
	s.Equal(requested, now.Operation().Identity)
	s.ErrorIs(now.Operation().Err, store.writeErr)
	s.ErrorIs(now.Err(), store.writeErr)
	s.Equal([]launchable.Identity{first}, snapshotOrder(now))
	s.Equal([]launchable.Identity{first}, snapshotOrder(old))
	s.close(p)
}

func (s *PreferencesSuite) TestSuccessfulCommitPublishesOrderWithoutMutatingPriorSnapshot() {
	first := launchable.Identity{ProviderID: "desktop", ItemID: "one"}
	second := launchable.Identity{ProviderID: "desktop", ItemID: "two"}
	store := newGatedPreferenceStore(s.T())
	p, changed := s.startKnown(store, []launchable.Identity{first})
	old := p.Snapshot()
	store.writeResult = []launchable.Identity{first, second}
	op, err := p.Set(second, true)
	s.Require().NoError(err)
	awaitPreference(s.T(), changed)
	close(store.writeGate)
	s.Require().Eventually(func() bool { return !p.Snapshot().Operation().Pending }, time.Second, time.Millisecond)
	committed := p.Snapshot()
	s.True(committed.Known())
	s.Equal([]launchable.Identity{first, second}, snapshotOrder(committed))
	s.Equal(op, committed.Operation().ID)
	s.NoError(committed.Err())
	s.Equal([]launchable.Identity{first}, snapshotOrder(old))
	s.False(old.Contains(second))
	s.close(p)
}

func (s *PreferencesSuite) TestShutdownCancelsAcceptedOperationAndRejectsLaterWrites() {
	first := launchable.Identity{ProviderID: "desktop", ItemID: "saved"}
	requested := launchable.Identity{ProviderID: "desktop", ItemID: "pending"}
	store := newGatedPreferenceStore(s.T())
	p, changed := s.startKnown(store, []launchable.Identity{first})
	op, err := p.Set(requested, true)
	s.Require().NoError(err)
	awaitPreference(s.T(), changed)
	s.close(p)
	terminal := p.Snapshot()
	s.False(terminal.Operation().Pending)
	s.Equal(op, terminal.Operation().ID)
	s.Equal(requested, terminal.Operation().Identity)
	s.ErrorIs(terminal.Operation().Err, context.Canceled)
	s.ErrorIs(terminal.Err(), context.Canceled)
	s.Equal([]launchable.Identity{first}, snapshotOrder(terminal))
	_, err = p.Set(first, false)
	s.ErrorIs(err, ErrClosed)
}

func (s *PreferencesSuite) TestRetirementWaitsForFavoriteCompletionAndRejectsFutureWrites() {
	first := launchable.Identity{ProviderID: "desktop", ItemID: "saved"}
	second := launchable.Identity{ProviderID: "desktop", ItemID: "pending"}
	command := launchable.Identity{ProviderID: "runix", ItemID: "shortcuts-group:retiring"}
	store := newGatedPreferenceStore(s.T())
	p, changed := s.startKnown(store, []launchable.Identity{first})
	store.writeResult = []launchable.Identity{first, second}
	_, err := p.Set(second, true)
	s.Require().NoError(err)
	awaitPreference(s.T(), changed)
	awaitPreference(s.T(), store.writeStart)

	commitCalled := make(chan struct{}, 1)
	retired := make(chan retirementResult, 1)
	go func() {
		committed, retireErr := p.Retire(context.Background(), command, func() (bool, error) {
			commitCalled <- struct{}{}
			return true, nil
		})
		retired <- retirementResult{committed: committed, err: retireErr}
	}()
	s.Require().Eventually(func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.retiring
	}, time.Second, time.Millisecond)
	select {
	case <-commitCalled:
		s.FailNow("retirement ran before the captured favorite completed")
	default:
	}
	_, err = p.Set(command, true)
	s.ErrorIs(err, ErrPreferencesBusy)

	close(store.writeGate)
	result := awaitPreference(s.T(), retired)
	s.True(result.committed)
	s.NoError(result.err)
	select {
	case <-commitCalled:
	default:
		s.Fail("retirement commit did not run")
	}
	_, err = p.Set(command, true)
	s.ErrorIs(err, ErrPreferencesRetired)
	_, err = p.Set(launchable.Identity{ProviderID: "note", ItemID: "missing"}, true)
	s.NoError(err, "unrelated missing identities stay configurable")
	s.close(p)
}

func snapshotOrder(snapshot *PreferenceSnapshot) []launchable.Identity {
	order := make([]launchable.Identity, snapshot.Len())
	for i := range order {
		order[i] = snapshot.At(i)
	}
	return order
}
