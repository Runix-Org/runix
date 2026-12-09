package runixcommands

import (
	"context"
	"testing"
	"time"

	"runix/internal/launchable"
	"runix/internal/search"

	"github.com/stretchr/testify/suite"
)

type ProviderSuite struct{ suite.Suite }

func TestProviderSuite(t *testing.T) { suite.Run(t, new(ProviderSuite)) }

func (s *ProviderSuite) TestAliasesRankingAndValidatedNavigation() {
	provider := NewProvider()
	registry, err := launchable.NewRegistry(provider)
	s.Require().NoError(err)
	defer registry.Close()
	updates := make(chan launchable.Update, 1)
	s.Require().NoError(registry.Start(context.Background(), func(update launchable.Update) { updates <- update }))
	var catalog *launchable.Catalog
	select {
	case update := <-updates:
		catalog = update.Catalog
	case <-time.After(time.Second):
		s.FailNow("internal commands did not become available")
	}
	id := launchable.Identity{ProviderID: "runix", ItemID: "settings"}
	personalization := search.Personalization{}
	for _, query := range []string{"Settings", "Preferences", "Настройки", "stngs", "settnigs", "pref", "нас"} {
		results := catalog.Search(context.Background(), query, personalization)
		s.Require().Len(results, 1, query)
		s.Equal(id.String(), results[0].ID)
	}
	shortcutsID := launchable.Identity{ProviderID: "runix", ItemID: "shortcuts-search"}
	for _, query := range []string{"Search Shortcuts", "shortcuts", "ярлыки", "поиск ярлыков"} {
		results := catalog.Search(context.Background(), query, personalization)
		s.Require().NotEmpty(results, query)
		s.Equal(shortcutsID.String(), results[0].ID, query)
	}
	_, shortcutsTarget, found := catalog.Lookup(shortcutsID.String())
	s.Require().True(found)
	shortcutsNavigation, shortcutsErr := registry.Execute(context.Background(), shortcutsTarget)
	s.Require().NoError(shortcutsErr)
	s.Equal("shortcuts-search", shortcutsNavigation.Navigation)
	shortcutsTarget.Generation++
	_, shortcutsErr = registry.Execute(context.Background(), shortcutsTarget)
	s.Error(shortcutsErr)

	s.Empty(catalog.Search(context.Background(), "zzzxqwv", personalization))
	_, target, ok := catalog.Lookup(id.String())
	s.Require().True(ok)
	result, err := registry.Execute(context.Background(), target)
	s.Require().NoError(err)
	s.Equal("settings", result.Navigation)
	target.Generation++
	_, err = registry.Execute(context.Background(), target)
	s.Error(err)
	createID := launchable.Identity{ProviderID: "runix", ItemID: "create-shortcut"}
	created := catalog.Search(context.Background(), "Create shortcut", personalization)
	s.Require().NotEmpty(created)
	s.Equal(createID.String(), created[0].ID)
	_, createTarget, found := catalog.Lookup(createID.String())
	s.Require().True(found)
	createdNavigation, createErr := registry.Execute(context.Background(), createTarget)
	s.Require().NoError(createErr)
	s.Equal("create-shortcut", createdNavigation.Navigation)
	createTarget.Generation++
	_, createErr = registry.Execute(context.Background(), createTarget)
	s.Error(createErr)
	historyID := launchable.Identity{ProviderID: "runix", ItemID: "notifications-history"}
	entries := catalog.Search(context.Background(), "notifications history", personalization)
	s.Require().NotEmpty(entries)
	s.Equal(historyID.String(), entries[0].ID)
	abbreviated := catalog.Search(context.Background(), "nh", personalization)
	s.Require().NotEmpty(abbreviated)
	s.Equal(historyID.String(), abbreviated[0].ID)
	_, historyTarget, found := catalog.Lookup(historyID.String())
	s.Require().True(found)
	openedHistory, historyErr := registry.Execute(context.Background(), historyTarget)
	s.Require().NoError(historyErr)
	s.Equal("notifications-history", openedHistory.Navigation)
	historyTarget.Generation++
	_, historyErr = registry.Execute(context.Background(), historyTarget)
	s.Error(historyErr)
	translateID := launchable.Identity{ProviderID: "runix", ItemID: "translate"}
	for _, query := range []string{"Translate", "translator", "перевод", "переводчик"} {
		translated := catalog.Search(context.Background(), query, personalization)
		s.Require().NotEmpty(translated, query)
		s.Equal(translateID.String(), translated[0].ID, query)
	}
	_, translateTarget, found := catalog.Lookup(translateID.String())
	s.Require().True(found)
	openedTranslate, translateErr := registry.Execute(context.Background(), translateTarget)
	s.Require().NoError(translateErr)
	s.Equal("translate", openedTranslate.Navigation)
	translateTarget.Generation++
	_, translateErr = registry.Execute(context.Background(), translateTarget)
	for _, command := range []struct{ id, query string }{
		{"notes-search", "поиск заметок"},
		{"notes-create", "создать заметку"},
		{"notes-open-last", "последняя заметка"},
		{"applications-search", "apps"},
		{"commands-search", "commands"},
	} {
		results := catalog.Search(context.Background(), command.query, personalization)
		s.Require().NotEmpty(results, command.id)
		identity := launchable.Identity{ProviderID: "runix", ItemID: command.id}
		s.Equal(identity.String(), results[0].ID)
		_, target, found := catalog.Lookup(results[0].ID)
		s.Require().True(found)
		result, executeErr := registry.Execute(context.Background(), target)
		s.Require().NoError(executeErr)
		s.Equal(command.id, result.Navigation)
		target.Generation++
		_, executeErr = registry.Execute(context.Background(), target)
		s.Error(executeErr)
	}
	s.Error(translateErr)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = provider.Execute(ctx, "settings", 1)
	s.ErrorIs(err, context.Canceled)
	provider.Close()
	_, err = provider.Execute(context.Background(), "settings", 1)
	s.Error(err)
}
