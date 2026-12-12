package shortcuts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/desktop"
	"runix/internal/launchable"
	"runix/internal/search"
)

func init() {
	name := filepath.Base(os.Args[0])
	if strings.HasPrefix(name, "runix-shortcut-helper-") && os.Getenv("RUNIX_SHORTCUT_HELPER") == "1" {
		// #nosec G703 -- Private helper subprocess receives its test-owned report path.
		_ = os.WriteFile(os.Getenv("RUNIX_SHORTCUT_REPORT"), []byte(strings.Join(os.Args, "\n")), 0o600)
		os.Exit(0)
	}
}

type ProviderSuite struct{ suite.Suite }

func TestProviderSuite(t *testing.T) { suite.Run(t, new(ProviderSuite)) }

func (s *ProviderSuite) start(env datadb.Environment) (*Provider, <-chan launchable.ProviderUpdate) {
	s.T().Helper()
	updates := make(chan launchable.ProviderUpdate, 8)
	data, err := datadb.Open(context.Background(), env)
	if data != nil {
		s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	}
	provider := NewProvider(data, err, nil, nil, nil)
	s.Require().NoError(provider.Start(context.Background(), func(update launchable.ProviderUpdate) {
		updates <- update
	}))
	s.T().Cleanup(provider.Close)
	return provider, updates
}

func (s *ProviderSuite) initial(updates <-chan launchable.ProviderUpdate) *launchable.Snapshot {
	s.T().Helper()
	select {
	case update := <-updates:
		s.Require().NotNil(update.Snapshot)
		return update.Snapshot
	case <-time.After(5 * time.Second):
		s.T().Fatal("shortcut provider did not publish its initial catalog")
		return nil
	}
}

func (s *ProviderSuite) TestLoadsPersistedShortcutRecords() {
	env := datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")}
	owner, err := datadb.Open(context.Background(), env)
	s.Require().NoError(err)
	store, err := Open(context.Background(), owner)
	s.Require().NoError(err)
	item, err := store.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "Saved", URL: "https://saved.invalid/", Description: "From storage",
	})
	s.Require().NoError(err)
	s.Require().NoError(owner.Close(context.Background()))
	_, updates := s.start(env)
	snapshot := s.initial(updates)
	s.Equal(uint64(1), snapshot.Generation())
	items := snapshot.Items()
	s.Require().Len(items, 1)
	s.Equal(item.ID, items[0].ID)
	s.Equal(item.Name, items[0].Title)
	s.Equal(item.Description, items[0].Subtitle)
}

func (s *ProviderSuite) TestDescriptionSearchExcludesURLAndMutationPreservesIdentity() {
	p, updates := s.start(datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")})
	initial := s.initial(updates)
	s.Empty(initial.Items())
	created, err := p.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "Reading", URL: "https://secret.invalid/private", Description: "reference notes",
	})
	s.Require().NoError(err)
	createdSnapshot := s.initial(updates)
	s.Equal(initial.Generation()+1, createdSnapshot.Generation())
	items := createdSnapshot.Items()
	s.Require().Len(items, 1)
	s.Equal(created.ID, items[0].ID)
	s.Equal("Reading", items[0].Title)
	s.Equal("reference notes", items[0].Subtitle)
	s.Equal("runix-shortcut", items[0].IconName)
	s.Equal("Shortcut", items[0].Type)
	s.Equal("Open Shortcut", items[0].PrimaryAction)
	s.Equal([]search.Field{
		{Kind: search.FieldName, Value: "Reading"},
		{Kind: search.FieldComment, Value: "reference notes"},
	}, items[0].Fields)
	index := search.NewIndex([]search.Record{{
		ID: created.ID, Title: items[0].Title, Fields: items[0].Fields,
	}}, search.DefaultPolicy())
	s.Len(index.Search(context.Background(), "reference"), 1)
	s.Empty(index.Search(context.Background(), "secret"))
	s.Len(index.Search(context.Background(), "notes ref"), 1)
	for _, query := range []string{"rfrnc", "referneec", "ference", "no"} {
		s.Empty(index.Search(context.Background(), query), query)
	}
	updated, err := p.Update(context.Background(), Shortcut{
		ID: created.ID, Revision: created.Revision, GroupID: GeneralGroupID, Name: "Updated",
		URL: "https://other.invalid/", Description: "new notes",
	})
	s.Require().NoError(err)
	s.Equal(created.ID, updated.ID)
	s.Equal(created.Revision+1, updated.Revision)
	updatedSnapshot := s.initial(updates)
	s.Equal(createdSnapshot.Generation()+1, updatedSnapshot.Generation())
	s.Equal(created.ID, updatedSnapshot.Items()[0].ID)
	_, err = p.Execute(context.Background(), created.ID, createdSnapshot.Generation())
	s.Error(err)
}

func (s *ProviderSuite) TestStaleMutationsDoNotPublishAndDeleteRemovesRecord() {
	p, updates := s.start(datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")})
	s.initial(updates)
	created, err := p.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "One", URL: "https://one.invalid/",
	})
	s.Require().NoError(err)
	snapshot := s.initial(updates)
	_, err = p.Update(context.Background(), Shortcut{
		ID: created.ID, Revision: created.Revision + 1, GroupID: GeneralGroupID, Name: "Stale", URL: created.URL,
	})
	s.ErrorIs(err, ErrConflict)
	select {
	case update := <-updates:
		s.Fail("failed update published", update)
	default:
	}
	s.ErrorIs(p.Delete(context.Background(), created.ID, created.Revision+1), ErrConflict)
	select {
	case update := <-updates:
		s.Fail("failed delete published", update)
	default:
	}
	s.NoError(p.Delete(context.Background(), created.ID, created.Revision))
	removed := s.initial(updates)
	s.Empty(removed.Items())
	s.ErrorIs(p.Delete(context.Background(), created.ID, created.Revision), ErrConflict)
	s.Equal(snapshot.Generation()+1, removed.Generation())
}

func (s *ProviderSuite) TestCaptureRejectsBusyStaleAndDeletedSources() {
	p, updates := s.start(datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")})
	s.initial(updates)
	item, err := p.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "One", URL: "https://one.invalid/",
	})
	s.Require().NoError(err)
	before := s.initial(updates)
	captured, err := p.Capture(item.ID, before.Generation())
	s.Require().NoError(err)
	s.Equal(item, captured)
	p.mu.Lock()
	_, err = p.Capture(item.ID, before.Generation())
	p.mu.Unlock()
	s.Error(err, "capture must not wait behind an active storage operation")
	item.Name = "Renamed"
	updated, err := p.Update(context.Background(), item)
	s.Require().NoError(err)
	after := s.initial(updates)
	_, err = p.Capture(item.ID, before.Generation())
	s.Error(err)
	captured, err = p.Capture(item.ID, after.Generation())
	s.Require().NoError(err)
	s.Equal(updated, captured)
	s.Require().NoError(p.Delete(context.Background(), updated.ID, updated.Revision))
	removed := s.initial(updates)
	_, err = p.Capture(item.ID, removed.Generation())
	s.Error(err)
}

func (s *ProviderSuite) TestLoadFailurePublishesIsolatedDiagnostic() {
	env := datadb.Environment{DataHome: "relative", Home: "relative"}
	p, updates := s.start(env)
	snapshotUpdates, unsubscribe := p.SubscribeSnapshots()
	defer unsubscribe()
	update := s.initial(updates)
	s.Empty(update.Items())
	diagnostics := update.Diagnostics()
	s.Require().Len(diagnostics, 1)
	s.Equal("shortcut", diagnostics[0].ProviderID)
	s.Equal("start", diagnostics[0].Code)
	var failure SnapshotUpdate
	deadline := time.After(5 * time.Second)
	for failure.Err == nil {
		select {
		case failure = <-snapshotUpdates:
		case <-deadline:
			s.FailNow("snapshot load failure was not published")
		}
	}
	lateUpdates, unsubscribeLate := p.SubscribeSnapshots()
	defer unsubscribeLate()
	lateFailure := <-lateUpdates
	s.Error(lateFailure.Err)
	_, err := p.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "Unavailable", URL: "https://invalid.test/",
	})
	s.Error(err)
}

func (s *ProviderSuite) TestExecuteUsesCurrentDefaultAndPrivateMode() {
	directory := s.T().TempDir()
	applications := filepath.Join(directory, "applications")
	path := filepath.Join(directory, "bin")
	s.Require().NoError(os.MkdirAll(applications, 0o700))
	s.Require().NoError(os.MkdirAll(path, 0o700))
	binary, err := os.Executable()
	s.Require().NoError(err)
	for _, id := range []string{"a.desktop", "b.desktop"} {
		name := strings.TrimSuffix(id, ".desktop")
		execName := "runix-shortcut-helper-" + name
		s.Require().NoError(os.Symlink(binary, filepath.Join(path, execName)))
		metadata := "MimeType=x-scheme-handler/http;x-scheme-handler/https;\n" +
			"Actions=new-private-window;\n[Desktop Action new-private-window]\n" +
			"Name=Private\nExec=" + execName + " private %u\n"
		contents := "[Desktop Entry]\nType=Application\nName=" + name + "\nExec=" + execName + " %u\n" + metadata
		s.Require().NoError(os.WriteFile(filepath.Join(applications, id), []byte(contents), 0o600))
	}
	report := filepath.Join(directory, "report")
	environment := []string{"PATH=" + path, "RUNIX_SHORTCUT_HELPER=1", "RUNIX_SHORTCUT_REPORT=" + report}
	browsers := desktop.NewBrowsers(environment)
	defer browsers.Close()
	config := desktop.CatalogConfig{Roots: []string{applications}, Path: path}
	desktopSnapshot, err := desktop.Discover(context.Background(), config, 9)
	s.Require().NoError(err)
	browsers.Update(desktopSnapshot)
	defaultID := "b.desktop"
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(directory, "data")})
	s.Require().NoError(err)
	defer data.Close(context.Background())
	provider := NewProvider(data, nil, browsers, func() string { return defaultID }, nil)
	updates := make(chan launchable.ProviderUpdate, 8)
	s.Require().NoError(provider.Start(context.Background(), func(update launchable.ProviderUpdate) {
		updates <- update
	}))
	defer provider.Close()
	s.initial(updates)
	created, err := provider.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "Private link", URL: "https://example.invalid/path", Private: true,
	})
	s.Require().NoError(err)
	snapshot := s.initial(updates)
	_ = os.Remove(report)
	_, err = provider.Execute(context.Background(), created.ID, snapshot.Generation())
	s.Require().NoError(err)
	s.Equal([]string{filepath.Join(path, "runix-shortcut-helper-b"), "private", created.URL}, s.waitReport(report))
	updatedDesktop, err := desktop.Discover(context.Background(), config, 10)
	s.Require().NoError(err)
	browsers.Update(updatedDesktop)
	defaultID = "a.desktop"
	_ = os.Remove(report)
	_, err = provider.Execute(context.Background(), created.ID, snapshot.Generation())
	s.Require().NoError(err)
	s.Equal([]string{filepath.Join(path, "runix-shortcut-helper-a"), "private", created.URL}, s.waitReport(report))
}

func (s *ProviderSuite) waitReport(path string) []string {
	s.T().Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			lines := strings.Split(string(data), "\n")
			if len(lines) >= 2 && lines[0] != "" {
				return lines
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.T().Fatal("browser helper did not write its report")
	return nil
}

func (s *ProviderSuite) TestGroupCommandPublicationTracksEffectiveCommandsOnly() {
	provider, _ := s.start(datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")})
	updates, unsubscribe := provider.SubscribeGroupCommands()
	defer unsubscribe()
	var initial GroupCommands
	select {
	case initial = <-updates:
	case <-time.After(5 * time.Second):
		s.FailNow("initial group commands did not load")
	}
	s.Require().Len(initial.Groups, 1)
	s.Equal(GeneralGroupID, initial.Groups[0].ID)
	_, err := provider.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "One", URL: "https://one.invalid/",
	})
	s.Require().NoError(err)
	select {
	case update := <-updates:
		s.Fail("shortcut-only mutation changed group commands", update)
	default:
	}
	group, err := provider.CreateGroup(context.Background(), NewGroup("Reading"))
	s.Require().NoError(err)
	created := <-updates
	s.Equal(initial.Generation+1, created.Generation)
	group.ShowInRoot = !group.ShowInRoot
	group, err = provider.UpdateGroup(context.Background(), group)
	s.Require().NoError(err)
	select {
	case update := <-updates:
		s.Fail("visibility-only mutation changed group commands", update)
	default:
	}
	group.Name = "Research"
	group, err = provider.UpdateGroup(context.Background(), group)
	s.Require().NoError(err)
	renamed := <-updates
	s.Equal(created.Generation+1, renamed.Generation)
	var found bool
	for _, candidate := range renamed.Groups {
		if candidate.ID == group.ID {
			found = true
			s.Equal(group.Name, candidate.Name)
		}
	}
	s.True(found)
}

func (s *ProviderSuite) TestSnapshotSubscriptionTracksCommittedMembership() {
	provider, _ := s.start(datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")})
	updates, unsubscribe := provider.SubscribeSnapshots()
	defer unsubscribe()
	var initial SnapshotUpdate
	deadline := time.After(5 * time.Second)
	for !initial.Ready {
		select {
		case initial = <-updates:
		case <-deadline:
			s.FailNow("initial snapshot did not load")
		}
	}
	s.Require().Len(initial.Snapshot.Groups, 1)
	created, err := provider.Create(context.Background(), Shortcut{
		GroupID: GeneralGroupID, Name: "One", URL: "https://one.invalid/",
	})
	s.Require().NoError(err)
	committed := <-updates
	s.Require().True(committed.Ready)
	s.Require().Len(committed.Snapshot.Shortcuts, 1)
	s.Equal(created.ID, committed.Snapshot.Shortcuts[0].ID)
	group, err := provider.CreateGroup(context.Background(), NewGroup("Reading"))
	s.Require().NoError(err)
	committed = <-updates
	s.Require().True(committed.Ready)
	s.Require().Len(committed.Snapshot.Groups, 2)
	var found bool
	for _, candidate := range committed.Snapshot.Groups {
		if candidate.ID == group.ID {
			found = true
		}
	}
	s.True(found)
}

func (s *ProviderSuite) TestShortcutItemsCarryCommittedGroupVisibility() {
	provider, updates := s.start(datadb.Environment{DataHome: filepath.Join(s.T().TempDir(), "data")})
	s.initial(updates)
	group := NewGroup("Hidden from search")
	group.ShowInRoot = true
	group.IncludeInSearch = false
	group, err := provider.CreateGroup(context.Background(), group)
	s.Require().NoError(err)
	s.initial(updates)
	created, err := provider.Create(context.Background(), Shortcut{
		GroupID: group.ID, Name: "Saved", URL: "https://saved.invalid/",
	})
	s.Require().NoError(err)
	snapshot := s.initial(updates)
	s.Require().Len(snapshot.Items(), 1)
	item := snapshot.Items()[0]
	s.Equal(created.GroupID, item.GroupID)
	s.False(item.HideInRoot)
	s.True(item.HideInSearch)
}
