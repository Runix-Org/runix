package notes

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/search"
)

type providerSuite struct {
	suite.Suite
	data     *datadb.Store
	store    *Store
	provider *Provider
	update   chan launchable.ProviderUpdate
}

func TestProviderSuite(t *testing.T) { suite.Run(t, new(providerSuite)) }

func (s *providerSuite) SetupTest() {
	ctx := context.Background()
	var err error
	s.data, err = datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")})
	s.Require().NoError(err)
	s.store, err = Open(ctx, s.data, nil)
	s.Require().NoError(err)
	s.provider = NewProvider(s.store, nil)
	s.update = make(chan launchable.ProviderUpdate, 8)
	s.Require().NoError(s.provider.Start(ctx, func(update launchable.ProviderUpdate) { s.update <- update }))
}

func (s *providerSuite) TearDownTest() {
	s.provider.Close()
	s.Require().NoError(s.data.Close(context.Background()))
}

func (s *providerSuite) TestEmptyInitialSnapshotCompletesLoading() {
	s.Require().Eventually(func() bool { return len(s.update) > 0 }, time.Second, time.Millisecond)
	initial := <-s.update
	s.NotZero(initial.Snapshot.Generation())
	s.Empty(initial.Snapshot.Items())
}

func (s *providerSuite) TestTitleOnlySnapshotAndValidatedNavigation() {
	ctx := context.Background()
	note, err := s.store.Save(ctx, Note{Title: "Private title", Content: "# Private title\n\nsecret body"})
	s.Require().NoError(err)
	s.Require().NoError(s.provider.Refresh())
	var update launchable.ProviderUpdate
	for {
		update = <-s.update
		if len(update.Snapshot.Items()) == 1 && update.Snapshot.Items()[0].ID == note.ID {
			break
		}
	}
	items := update.Snapshot.Items()
	s.Require().Len(items, 1)
	s.Equal(note.ID, items[0].ID)
	s.Equal("Private title", items[0].Title)
	s.Empty(items[0].Subtitle)
	s.Equal([]search.Field{{Kind: search.FieldName, Value: "Private title"}}, items[0].Fields)
	registry, err := launchable.NewRegistry(NewProvider(s.store, nil))
	s.Require().NoError(err)
	defer registry.Close()
	s.Require().NoError(registry.Start(ctx, func(launchable.Update) {}))
	s.Require().Eventually(func() bool { return !registry.Catalog().Loading() }, time.Second, time.Millisecond)
	s.Len(registry.Catalog().Search(ctx, "Private", search.Personalization{}), 1)
	s.Empty(registry.Catalog().Search(ctx, "secret", search.Personalization{}))
	result, err := s.provider.Execute(ctx, note.ID, s.provider.generation)
	s.Require().NoError(err)
	s.Equal("note:"+note.ID, result.Navigation)
	_, err = s.store.SoftDelete(ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	_, err = s.provider.Execute(ctx, note.ID, s.provider.generation)
	s.ErrorIs(err, ErrNotFound)
}

func (s *providerSuite) TestBodyOnlyRefreshKeepsGeneration() {
	ctx := context.Background()
	note, err := s.store.Save(ctx, Note{Title: "Same title", Content: "# Same title\n\nfirst body"})
	s.Require().NoError(err)
	s.Require().NoError(s.provider.Refresh())
	generation := s.provider.generation
	note.Content = "# Same title\n\nchanged body only"
	_, err = s.store.Save(ctx, note)
	s.Require().NoError(err)
	s.Require().NoError(s.provider.Refresh())
	s.Equal(generation, s.provider.generation)
}

func (s *providerSuite) TestRefreshFailureRetainsLastGoodItems() {
	ctx := context.Background()
	_, err := s.store.Save(ctx, Note{Title: "Committed title", Content: "Committed title"})
	s.Require().NoError(err)
	s.Require().NoError(s.provider.Refresh())
	before := s.provider.publishedItems
	s.provider.initialErr = errors.New("test storage failure")
	s.Error(s.provider.Refresh())
	s.Equal(before, s.provider.publishedItems)
	s.Require().NotEmpty(s.provider.diagnostics)
	s.Contains(s.provider.diagnostics[0].Message, "test storage failure")
}

func (s *providerSuite) TestConcurrentRefreshesPublishNoRedundantGenerations() {
	_, err := s.store.Save(context.Background(), Note{Title: "Stable title", Content: "Stable title"})
	s.Require().NoError(err)
	s.Require().NoError(s.provider.Refresh())
	generation := s.provider.generation
	s.provider.mu.Lock()
	s.provider.initialErr = errors.New("test storage failure")
	s.provider.mu.Unlock()
	var workers sync.WaitGroup
	for range 8 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			_ = s.provider.Refresh()
		}()
	}
	workers.Wait()
	s.Equal(generation+1, s.provider.generation)
	s.Len(s.provider.publishedItems, 1)
}
