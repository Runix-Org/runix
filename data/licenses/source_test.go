package licenses

import (
	"io/fs"
	"runtime"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/suite"

	"runix/data/icons"
	"runix/data/themes"
)

type InventorySuite struct{ suite.Suite }

func TestInventorySuite(t *testing.T) { suite.Run(t, new(InventorySuite)) }

func (s *InventorySuite) TestShippedInventoryCoverageAndLocalNotices() {
	components, err := Load()
	s.Require().NoError(err)
	byID := make(map[string]Component, len(components))
	for _, component := range components {
		byID[component.ID] = component
	}
	for _, id := range []string{
		"go-runtime", "cobra", "pflag", "miqt", "qt", "lucide-icons", "raycast-themes", "libqalculate",
		"vendored-protocols", "gmp", "mpfr", "qt6core", "wayland-client", "xkbcommon", "fsnotify",
		"dbus", "go-edlib", "fuzzy", "transitext", "x-sys", "x-text", "sqlite", "indirect-go-modules",
	} {
		s.Require().Contains(byID, id, "shipped dependency missing: %s", id)
		s.NotEmpty(byID[id].Text)
	}
	s.Contains(byID["lucide-icons"].Text, icons.Notices()["LICENSE"])
	s.Contains(byID["raycast-themes"].Text, "Copyright (c) 2024 Raycast Technologies Ltd")
	s.Contains(byID["raycast-themes"].Text, "1298a944166d53d59e6211609366cbfdd08da623")
	s.Contains(byID["go-runtime"].Text, "The Go Authors")
	s.Equal(runtime.Version(), byID["go-runtime"].Version)
	s.Contains(byID["sqlite"].Text, "SQLite")
}

func (s *InventorySuite) TestLoadReturnsImmutableURLs() {
	first, err := Load()
	s.Require().NoError(err)
	first[0].URLs = append(first[0].URLs, "https://invalid.example")
	second, err := Load()
	s.Require().NoError(err)
	s.NotContains(second[0].URLs, "https://invalid.example")
	s.True(Contains("lucide-icons"))
	s.False(Contains("not-a-component"))
	s.False(Contains(""))
}

func (s *InventorySuite) TestSourceNoticesAreCompleteAndDistinct() {
	components, err := Load()
	s.Require().NoError(err)
	byID := make(map[string]Component, len(components))
	for _, component := range components {
		byID[component.ID] = component
	}
	for name, text := range icons.Notices() {
		s.NotEmpty(text, name)
		s.Contains(byID["lucide-icons"].Text, text, name)
	}
	for _, name := range []string{"bundled/LICENSE", "bundled/manifest.json"} {
		text, readErr := themes.Source.ReadFile(name)
		s.Require().NoError(readErr)
		s.Contains(byID["raycast-themes"].Text, string(text))
	}
	s.Contains(byID["raycast-themes"].Text, "Lucas de França")
}

func (s *InventorySuite) TestBuildRejectsMissingAndEmptyReferences() {
	entry := record{
		ID: "component", Name: "Component", Purpose: "Used by the product", License: "MIT",
		Notices: []string{"missing.txt"},
	}
	_, err := build([]record{entry}, fstest.MapFS{}, func(string) (string, error) { return "", nil })
	s.ErrorContains(err, "notice missing.txt")
	entry.Notices = []string{"empty.txt"}
	_, err = build([]record{entry}, fstest.MapFS{
		"notices/empty.txt": &fstest.MapFile{},
	}, func(string) (string, error) { return "", nil })
	s.ErrorContains(err, "is empty")
	entry.Notices = []string{"present.txt"}
	entry.Sources = []string{"missing-source"}
	_, err = build([]record{entry}, fstest.MapFS{
		"notices/present.txt": &fstest.MapFile{Data: []byte("notice")},
	}, func(string) (string, error) { return "", fs.ErrNotExist })
	s.ErrorContains(err, "source missing-source")
}

func (s *InventorySuite) TestBuildRejectsCorruptInventory() {
	entries := []record{
		{ID: "same", Name: "A", Purpose: "P", License: "L", Notices: []string{"present.txt"}},
		{ID: "same", Name: "B", Purpose: "P", License: "L", Notices: []string{"present.txt"}},
	}
	_, err := build(entries, fstest.MapFS{
		"notices/present.txt": &fstest.MapFile{Data: []byte("notice")},
	}, func(string) (string, error) { return "", nil })
	s.ErrorContains(err, "invalid license inventory entry")
	_, err = build(nil, fstest.MapFS{}, func(string) (string, error) { return "", nil })
	s.ErrorContains(err, "empty")
}

func (s *InventorySuite) TestBuildRejectsUnsafeSourceLinks() {
	for _, address := range []string{
		"file:///etc/passwd", "javascript:alert(1)", "https://user:pass@example.com/", "https:///missing-host",
	} {
		s.Run(address, func() {
			entry := record{
				ID: "component", Name: "Component", Purpose: "Used by the product", License: "MIT",
				URLs: []string{address}, Notices: []string{"notice.txt"},
			}
			_, err := build([]record{entry}, fstest.MapFS{
				"notices/notice.txt": &fstest.MapFile{Data: []byte("notice")},
			}, func(string) (string, error) { return "", nil })
			s.ErrorContains(err, "invalid source link")
		})
	}
}
