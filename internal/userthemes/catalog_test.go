package userthemes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"runix/internal/theme"

	"github.com/stretchr/testify/suite"
)

type catalogSuite struct{ suite.Suite }

func TestCatalogSuite(t *testing.T) { suite.Run(t, new(catalogSuite)) }

func (s *catalogSuite) source(name string) []byte {
	s.T().Helper()
	bundled, err := theme.Bundled()
	s.Require().NoError(err)
	entry, ok := bundled.Lookup(theme.DefaultDarkID)
	s.Require().True(ok)
	var document map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal([]byte(entry.Original), &document))
	encodedName, err := json.Marshal(name)
	s.Require().NoError(err)
	document["name"] = encodedName
	data, err := json.Marshal(document)
	s.Require().NoError(err)
	return data
}

func (s *catalogSuite) write(path, name string) {
	s.T().Helper()
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	s.Require().NoError(os.WriteFile(path, s.source(name), 0o600))
}

func (s *catalogSuite) TestCatalogKeepsValidDuplicatesAndRejectsUnsafeFiles() {
	root := s.T().TempDir()
	s.write(filepath.Join(root, "nested", "first.json"), "Same name")
	s.write(filepath.Join(root, "second.json"), "Same name")
	s.Require().NoError(os.WriteFile(filepath.Join(root, "broken.json"), []byte("{bad"), 0o600))
	s.Require().NoError(os.WriteFile(filepath.Join(root, "large.json"), []byte(strings.Repeat(" ", MaxSize+1)), 0o600))
	outside := s.T().TempDir()
	s.write(filepath.Join(outside, "hidden.json"), "Outside")
	s.Require().NoError(os.Symlink(outside, filepath.Join(root, "linked-folder")))
	s.Require().NoError(os.Symlink(filepath.Join(outside, "hidden.json"), filepath.Join(root, "linked.json")))
	s.Require().NoError(syscall.Mkfifo(filepath.Join(root, "pipe.json"), 0o600))
	snapshot := Load(root)
	s.Require().NotNil(snapshot.Catalog)
	s.Len(snapshot.Catalog.List(theme.Dark), 2)
	for _, id := range []string{"user/nested/first.json", "user/second.json"} {
		entry, ok := snapshot.Catalog.Lookup(id)
		s.True(ok, id)
		s.Equal("Same name", entry.Name)
	}
	paths := make([]string, 0, len(snapshot.Problems))
	for _, problem := range snapshot.Problems {
		paths = append(paths, problem.Path)
		s.Error(problem.Err)
	}
	s.Equal([]string{"broken.json", "large.json", "linked.json", "pipe.json"}, paths)
}

func (s *catalogSuite) TestWatcherFollowsNestedAtomicSavesAndReplacedDirectories() {
	parent := s.T().TempDir()
	root := filepath.Join(parent, "themes")
	var mu sync.Mutex
	var latest Snapshot
	watcher := Watch(root, func(snapshot Snapshot) {
		mu.Lock()
		latest = snapshot
		mu.Unlock()
	})
	defer watcher.Close()
	wait := func(predicate func(Snapshot) bool) {
		s.T().Helper()
		s.Require().Eventually(func() bool {
			mu.Lock()
			defer mu.Unlock()
			return latest.Catalog != nil && predicate(latest)
		}, 2*time.Second, 5*time.Millisecond)
	}
	named := func(name string) func(Snapshot) bool {
		return func(snapshot Snapshot) bool {
			entry, ok := snapshot.Catalog.Lookup("user/nested/live.json")
			return ok && entry.Name == name && len(snapshot.Problems) == 0
		}
	}
	wait(func(snapshot Snapshot) bool { return len(snapshot.Catalog.List("")) == 0 })
	path := filepath.Join(root, "nested", "live.json")
	s.write(path, "Created after watch")
	wait(named("Created after watch"))
	temporary := filepath.Join(root, "nested", "save.tmp")
	s.write(temporary, "Atomic save")
	s.Require().NoError(os.Rename(temporary, path))
	wait(named("Atomic save"))
	s.Require().NoError(os.WriteFile(path, []byte("{bad"), 0o600))
	wait(func(snapshot Snapshot) bool {
		_, ok := snapshot.Catalog.Lookup("user/nested/live.json")
		return !ok && len(snapshot.Problems) == 1 && snapshot.Problems[0].Path == "nested/live.json"
	})
	s.write(path, "Fixed")
	wait(named("Fixed"))
	// Rename and recreate within one debounce interval: the old inode's watch must not survive by path alone.
	s.Require().NoError(os.Rename(root, filepath.Join(parent, "old-themes")))
	s.write(path, "Replaced root")
	wait(named("Replaced root"))
	s.write(path, "After root replacement")
	wait(named("After root replacement"))
	s.Require().NoError(os.Rename(filepath.Join(root, "nested"), filepath.Join(root, "old-nested")))
	s.write(path, "Replaced nested")
	wait(named("Replaced nested"))
	s.write(path, "After nested replacement")
	wait(named("After nested replacement"))
}
