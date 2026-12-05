package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"runix/internal/launchable"
	"runix/internal/search"

	"github.com/stretchr/testify/suite"
)

type ProviderSuite struct{ suite.Suite }

func TestProviderSuite(t *testing.T) { suite.Run(t, new(ProviderSuite)) }

func (s *ProviderSuite) TestStartRejectsCancelledContext() {
	provider := NewProvider(CatalogConfig{}, nil)
	defer provider.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.ErrorIs(provider.Start(ctx, func(launchable.ProviderUpdate) {}), context.Canceled)
}

func (s *ProviderSuite) TestProjectionAndTypedSearchMetadata() {
	root := s.T().TempDir()
	path := filepath.Join(root, "app.desktop")
	data := "[Desktop Entry]\nType=Application\nName=Base Name\nName[fr]=Nom\n" +
		"GenericName=Editor\nGenericName[fr]=Rédacteur\nComment=HiddenComment\nComment[fr]=Commentaire\n" +
		"Keywords=HiddenWord;Other;hiddenword;\\s;semi\\;colon;\nKeywords[fr]=MotSecret;OTHER;\n" +
		"Categories=Utility;Text\\;Editor;utility;\nIcon=bad/name\nExec=/bin/true secret-exec\n"
	s.Require().NoError(os.WriteFile(path, []byte(data), 0o600))
	provider := NewProvider(CatalogConfig{Roots: []string{root}, Environment: Environment{Lang: "fr"}}, nil)
	defer provider.Close()
	updates := make(chan launchable.ProviderUpdate, 8)
	s.Require().NoError(provider.Start(context.Background(), func(value launchable.ProviderUpdate) {
		updates <- value
	}))
	var update launchable.ProviderUpdate
	s.Require().Eventually(func() bool {
		select {
		case update = <-updates:
			return true
		default:
			return false
		}
	}, time.Second*5, time.Millisecond*10)
	items := update.Snapshot.Items()
	s.Require().Len(items, 1)
	item := items[0]
	s.Equal("Nom", item.Title)
	s.Equal("Rédacteur", item.Subtitle)
	s.Empty(item.IconName)
	s.Empty(item.IconPath)
	s.Equal(uint64(1), update.Snapshot.Generation())
	contains := func(kind search.FieldKind, value string) bool {
		for _, field := range item.Fields {
			if field.Kind == kind && field.Value == value {
				return true
			}
		}
		return false
	}
	s.True(contains(search.FieldName, "Base Name"))
	s.True(contains(search.FieldName, "Nom"))
	s.True(contains(search.FieldGenericName, "Editor"))
	s.True(contains(search.FieldKeyword, "HiddenWord"))
	s.True(contains(search.FieldKeyword, "MotSecret"))
	s.True(contains(search.FieldGenericName, "Rédacteur"))
	s.True(contains(search.FieldComment, "HiddenComment"))
	s.True(contains(search.FieldComment, "Commentaire"))
	s.False(contains(search.FieldKeyword, "hiddenword"))
	s.False(contains(search.FieldKeyword, "OTHER"))
	s.False(contains(search.FieldKeyword, " "))
	index := search.NewIndex([]search.Record{{
		ID: item.ID, Title: item.Title, Subtitle: item.Subtitle, Fields: item.Fields,
	}}, search.DefaultPolicy())
	s.Len(index.Search(context.Background(), "base name hiddenword"), 1)
	for _, query := range []string{
		"nom editor", "rédacteur", "motsecret", "hidden comment", "commentaire", "semi;colon",
	} {
		s.Len(index.Search(context.Background(), query), 1, query)
	}
	for _, query := range []string{
		"wordother", "utilitytext", "secret-exec", root, "utility", "text;editor", "app.desktop",
	} {
		s.Empty(index.Search(context.Background(), query), query)
	}
	s.Equal("Rédacteur", index.Search(context.Background(), "hidden comment")[0].Subtitle)
}

func (s *ProviderSuite) TestContentLanguageProjectsSelectedAndBaseSearchFields() {
	root := s.T().TempDir()
	path := filepath.Join(root, "browser.desktop")
	data := "[Desktop Entry]\nType=Application\nName=Base Browser\n" +
		"Name[ru]=Русский браузер\nName[en]=English Browser\n" +
		"GenericName=Base generic\nGenericName[en]=Web Browser\n" +
		"Comment=Base comment\nComment[ru]=Русский комментарий\n" +
		"Keywords=base-key;\nKeywords[en]=selected-key;\n" +
		"MimeType=x-scheme-handler/http;\nExec=/bin/true %u\n"
	s.Require().NoError(os.WriteFile(path, []byte(data), 0o600))
	config := CatalogConfig{
		Roots:       []string{root},
		Environment: Environment{Lang: "ru_RU.UTF-8", ContentLanguage: "en"},
	}
	snapshot, err := Discover(context.Background(), config, 1)
	s.Require().NoError(err)
	record, exists := snapshot.Lookup("browser.desktop")
	s.Require().True(exists)
	s.Equal("English Browser", record.Entry.Name.Selected)
	browsers := NewBrowsers(nil)
	defer browsers.Close()
	browsers.Update(snapshot)
	s.Require().Len(browsers.Snapshot().Choices, 1)
	s.Equal("English Browser", browsers.Snapshot().Choices[0].Name)

	provider := NewProvider(config, nil)
	defer provider.Close()
	updates := make(chan launchable.ProviderUpdate, 1)
	s.Require().NoError(provider.Start(context.Background(), func(value launchable.ProviderUpdate) {
		updates <- value
	}))
	var update launchable.ProviderUpdate
	s.Require().Eventually(func() bool {
		select {
		case update = <-updates:
			return true
		default:
			return false
		}
	}, time.Second*5, time.Millisecond*10)
	items := update.Snapshot.Items()
	s.Require().Len(items, 1)
	s.Equal("English Browser", items[0].Title)
	index := search.NewIndex([]search.Record{{
		ID: items[0].ID, Title: items[0].Title, Subtitle: items[0].Subtitle, Fields: items[0].Fields,
	}}, search.DefaultPolicy())
	for _, query := range []string{"English Browser", "Base Browser", "selected-key", "base-key"} {
		s.Len(index.Search(context.Background(), query), 1, query)
	}
	for _, query := range []string{"Русский браузер", "Русский комментарий"} {
		s.Empty(index.Search(context.Background(), query), query)
	}
}

func (s *ProviderSuite) TestRegistryLaunchAndRejectsRemovedTarget() {
	root := s.T().TempDir()
	path := filepath.Join(root, "app.desktop")
	write := func(exec string) {
		s.Require().NoError(os.WriteFile(path, []byte(
			"[Desktop Entry]\nType=Application\nName=Visible\nExec="+exec+"\n"), 0o600))
	}
	write("/bin/true")
	s.Require().NoError(os.WriteFile(filepath.Join(root, "runix.desktop"), []byte(
		"[Desktop Entry]\nType=Application\nName=runix\nExec=/bin/true\n"), 0o600))
	provider := NewProvider(CatalogConfig{Roots: []string{root}}, nil)
	registry, err := launchable.NewRegistry(provider)
	s.Require().NoError(err)
	defer registry.Close()
	s.Require().NoError(registry.Start(context.Background(), func(launchable.Update) {}))
	var initial *launchable.Catalog
	s.Require().Eventually(func() bool {
		initial = registry.Catalog()
		return initial != nil && initial.Count() == 1
	}, time.Second*5, time.Millisecond*10)
	id := (launchable.Identity{ProviderID: "desktop", ItemID: "app.desktop"}).String()
	_, target, ok := initial.Lookup(id)
	s.Require().True(ok)
	_, err = provider.Execute(context.Background(), "runix.desktop", target.Generation)
	s.EqualError(err, "desktop application is no longer visible")
	result, err := registry.Execute(context.Background(), target)
	s.NoError(err)
	s.Empty(result.Navigation)
	write("/bin/false")
	var latest *launchable.Catalog
	s.Require().Eventually(func() bool {
		latest = registry.Catalog()
		if latest == nil {
			return false
		}
		_, current, exists := latest.Lookup(id)
		return exists && current.Generation > target.Generation
	}, time.Second*8, time.Millisecond*20)
	_, err = registry.Execute(context.Background(), target)
	s.Error(err)
	_, current, ok := latest.Lookup(id)
	s.Require().True(ok)
	_, err = registry.Execute(context.Background(), current)
	s.NoError(err)
	s.Require().NoError(os.Remove(path))
	s.Require().Eventually(func() bool {
		catalog := registry.Catalog()
		return catalog != nil && catalog.Count() == 0
	}, time.Second*5, time.Millisecond*20)
	_, err = registry.Execute(context.Background(), current)
	s.Error(err)
}

func (s *ProviderSuite) TestLiveIconChangesAreInvalidated() {
	root := s.T().TempDir()
	icon := filepath.Join(root, "icon.png")
	s.Require().NoError(os.WriteFile(icon, []byte("first"), 0o600))
	path := filepath.Join(root, "app.desktop")
	data := "[Desktop Entry]\nType=Application\nName=Icon App\nIcon=" + icon + "\nExec=/bin/true\n"
	s.Require().NoError(os.WriteFile(path, []byte(data), 0o600))
	provider := NewProvider(CatalogConfig{Roots: []string{root}}, nil)
	registry, err := launchable.NewRegistry(provider)
	s.Require().NoError(err)
	defer registry.Close()
	updates := make(chan launchable.Update, 16)
	s.Require().NoError(registry.Start(context.Background(), func(update launchable.Update) { updates <- update }))
	s.Require().Eventually(func() bool { return len(updates) > 0 }, time.Second*5, time.Millisecond*10)
	for len(updates) > 0 {
		<-updates
	}
	s.Require().NoError(os.WriteFile(icon, []byte("second content"), 0o600))
	invalidated := false
	s.Require().Eventually(func() bool {
		select {
		case update := <-updates:
			for _, value := range update.InvalidatedIcons {
				if value == icon {
					invalidated = true
				}
			}
		default:
		}
		return invalidated
	}, time.Second*8, time.Millisecond*20)
}
