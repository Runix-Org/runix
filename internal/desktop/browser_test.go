package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

// The optional xdg-mime fixture is the test executable, not a shell script.
func init() {
	if filepath.Base(os.Args[0]) != "xdg-mime" || os.Getenv("RUNIX_ASSOC_HELPER") != "1" {
		return
	}
	// #nosec G703 -- owner-private report path supplied by the parent fixture.
	if os.WriteFile(os.Getenv("RUNIX_ASSOC_REPORT"), []byte(strings.Join(os.Args[1:], "\n")), 0o600) != nil {
		os.Exit(3)
	}
	if os.Getenv("RUNIX_ASSOC_HANG") == "1" {
		time.Sleep(time.Minute)
	}
	fmt.Println(os.Getenv("RUNIX_ASSOC_ID"))
	os.Exit(0)
}

type BrowserSuite struct{ launchFixtures }

func TestBrowserSuite(t *testing.T) { suite.Run(t, new(BrowserSuite)) }

func (s *BrowserSuite) writeBrowser(root, id, command, metadata string) {
	s.T().Helper()
	s.Require().NoError(os.MkdirAll(root, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(root, id), []byte(
		"[Desktop Entry]\nType=Application\nName="+id+"\nExec="+command+"\n"+metadata), 0o600))
}

func (s *BrowserSuite) catalog(root, path string, generation uint64) *Snapshot {
	s.T().Helper()
	snapshot, err := Discover(context.Background(), CatalogConfig{Roots: []string{root}, Path: path}, generation)
	s.Require().NoError(err)
	return snapshot
}

const (
	browserMIME    = "MimeType=x-scheme-handler/http;x-scheme-handler/https;\n"
	browserPrivate = "Actions=new-private-window;\n[Desktop Action new-private-window]\n" +
		"Name=Private\nExec=app private %u\n"
)

func (s *BrowserSuite) TestOrderedSchemeAwareFallbackAndExactURL() {
	for _, test := range []struct {
		name, pinned, defaultID, system, expected string
		query                                     bool
	}{
		{"pinned", "b.desktop", "a.desktop", "c.desktop", "b.desktop", false},
		{"runix", "gone.desktop", "b.desktop", "c.desktop", "b.desktop", false},
		{"system", "gone.desktop", "http.desktop", "c.desktop", "c.desktop", true},
		{"remaining sorted", "gone.desktop", "gone.desktop", "gone.desktop", "a.desktop", true},
		{"scheme mismatch", "http.desktop", "http.desktop", "http.desktop", "a.desktop", true},
	} {
		s.Run(test.name, func() {
			_, environment, reportPath, release := s.fixture()
			path := strings.TrimPrefix(environment[0], "PATH=")
			root := filepath.Join(path, "applications")
			for _, id := range []string{"a.desktop", "b.desktop", "c.desktop"} {
				s.writeBrowser(root, id, "app wrapper "+id+" %u", browserMIME)
			}
			s.writeBrowser(root, "http.desktop", "app http %u", "MimeType=x-scheme-handler/http;\n")
			binary, err := os.Executable()
			s.Require().NoError(err)
			s.Require().NoError(os.Symlink(binary, filepath.Join(path, "xdg-mime")))
			queryPath := filepath.Join(path, "association")
			environment = append(environment, "RUNIX_ASSOC_HELPER=1", "RUNIX_ASSOC_ID="+test.system,
				"RUNIX_ASSOC_REPORT="+queryPath)
			b := NewBrowsers(environment)
			defer b.Close()
			b.Update(s.catalog(root, path, 4))
			rawURL := "https://example.invalid/a?x=$(touch%20never);y=%u&z='quoted'#fragment"
			result, err := b.Open(context.Background(), URLRequest{
				URL: rawURL, BrowserID: test.pinned, DefaultBrowserID: test.defaultID, Generation: 4,
			})
			s.Require().NoError(err)
			s.Equal(test.expected, result.BrowserID)
			s.Empty(result.Diagnostics)
			report := s.capture(reportPath)
			s.Equal([]string{"wrapper", test.expected, rawURL}, report.Args)
			if test.query {
				query, readErr := os.ReadFile(queryPath)
				s.Require().NoError(readErr)
				s.Equal("query\ndefault\nx-scheme-handler/https", string(query))
			} else {
				s.NoFileExists(queryPath)
			}
			s.finish(report, release)
		})
	}
}

func (s *BrowserSuite) TestPreviewResolvesWithoutLaunching() {
	_, environment, reportPath, _ := s.fixture()
	path := strings.TrimPrefix(environment[0], "PATH=")
	root := filepath.Join(path, "applications")
	s.writeBrowser(root, "browser.desktop", "app ordinary %u", browserMIME)
	b := NewBrowsers(environment)
	defer b.Close()
	b.Update(s.catalog(root, path, 7))
	result, err := b.Preview(context.Background(), URLRequest{
		URL: "https://example.invalid/", BrowserID: "browser.desktop", Generation: 7,
	})
	s.Require().NoError(err)
	s.Equal("browser.desktop", result.BrowserID)
	s.NoFileExists(reportPath)
}

func (s *BrowserSuite) TestPrivateUsesOnlyDeclaredURLActionAndPreservesWrapper() {
	_, environment, reportPath, release := s.fixture()
	path := strings.TrimPrefix(environment[0], "PATH=")
	root := filepath.Join(path, "applications")
	s.writeBrowser(root, "ordinary.desktop", "app ordinary %u", browserMIME)
	s.writeBrowser(root, "private.desktop", "app ordinary %u", browserMIME+browserPrivate)
	b := NewBrowsers(environment)
	defer b.Close()
	b.Update(s.catalog(root, path, 1))
	view := b.Snapshot()
	s.Require().Len(view.Choices, 2)
	s.False(view.Choices[0].Private)
	s.True(view.Choices[1].Private)
	view.Choices[1].ID = "mutated"
	s.Equal("private.desktop", b.Snapshot().Choices[1].ID)
	rawURL := "http://example.invalid/private?q=%u&x=two%20words"
	result, err := b.Open(context.Background(), URLRequest{
		URL: rawURL, BrowserID: "ordinary.desktop", DefaultBrowserID: "private.desktop", Private: true, Generation: 1,
	})
	s.Require().NoError(err)
	s.Equal("private.desktop", result.BrowserID)
	report := s.capture(reportPath)
	s.Equal([]string{"private", rawURL}, report.Args)
	s.finish(report, release)
}

func (s *BrowserSuite) TestRefusesPrivateWithoutDeclaredURLCapability() {
	for _, actions := range []string{
		"", "[Desktop Action new-private-window]\nName=Private\nExec=app private %u\n",
		"Actions=new-private-window;\n[Desktop Action new-private-window]\nName=Private\nExec=app private\n",
		"Actions=new-private-window;\n[Desktop Action new-private-window]\nName=Private\nExec=app private %f\n",
		"Actions=new-private-window;\n[Desktop Action new-private-window]\nName=Private\nExec=app %u %U\n",
		"Actions=private-window;\n[Desktop Action private-window]\nName=Private\nExec=app private %u\n",
	} {
		s.Run(actions, func() {
			_, environment, report, _ := s.fixture()
			path := strings.TrimPrefix(environment[0], "PATH=")
			root := filepath.Join(path, "applications")
			s.writeBrowser(root, "browser.desktop", "app ordinary %u", browserMIME+actions)
			b := NewBrowsers(environment)
			defer b.Close()
			b.Update(s.catalog(root, path, 1))
			s.Require().Len(b.Snapshot().Choices, 1)
			s.False(b.Snapshot().Choices[0].Private)
			_, err := b.Open(context.Background(), URLRequest{
				URL: "https://example.invalid/", BrowserID: "browser.desktop", Private: true, Generation: 1,
			})
			s.Require().ErrorContains(err, "no browser supports")
			s.NoFileExists(report)
		})
	}
}

func (s *BrowserSuite) TestUnusableRoutesAreSkippedButAttemptFailureNeverRetries() {
	_, environment, report, _ := s.fixture()
	path := strings.TrimPrefix(environment[0], "PATH=")
	root := filepath.Join(path, "applications")
	s.writeBrowser(root, "a.desktop", "app first %u", browserMIME+"Path=/runix/nonexistent/directory\n")
	s.writeBrowser(root, "b.desktop", "app second %u", browserMIME)
	s.writeBrowser(root, "category.desktop", "app category %u", "Categories=WebBrowser;\n")
	s.writeBrowser(root, "missing.desktop", "not-installed %u", browserMIME)
	s.writeBrowser(root, "empty.desktop", "app no-url", browserMIME)
	b := NewBrowsers(environment)
	defer b.Close()
	b.Update(s.catalog(root, path, 1))
	s.Equal([]Browser{
		{ID: "a.desktop", Name: "a.desktop", HTTP: true, HTTPS: true},
		{ID: "b.desktop", Name: "b.desktop", HTTP: true, HTTPS: true},
	}, b.Snapshot().Choices)
	result, err := b.Open(context.Background(), URLRequest{
		URL: "https://example.invalid/", BrowserID: "missing.desktop", DefaultBrowserID: "a.desktop", Generation: 1,
	})
	s.Require().Error(err)
	s.Equal("a.desktop", result.BrowserID)
	s.NoFileExists(report)
}

func (s *BrowserSuite) TestOptionalAssociationFailureAndTimeoutPermitRemainingBrowser() {
	for _, mode := range []string{"missing", "invalid", "timeout"} {
		s.Run(mode, func() {
			_, environment, reportPath, release := s.fixture()
			path := strings.TrimPrefix(environment[0], "PATH=")
			root := filepath.Join(path, "applications")
			s.writeBrowser(root, "browser.desktop", "app remaining %U", browserMIME)
			if mode != "missing" {
				binary, err := os.Executable()
				s.Require().NoError(err)
				s.Require().NoError(os.Symlink(binary, filepath.Join(path, "xdg-mime")))
				environment = append(environment, "RUNIX_ASSOC_HELPER=1", "RUNIX_ASSOC_ID=invalid",
					"RUNIX_ASSOC_REPORT="+filepath.Join(path, "query"))
				if mode == "timeout" {
					environment = append(environment, "RUNIX_ASSOC_HANG=1")
				}
			}
			b := NewBrowsers(environment)
			defer b.Close()
			b.Update(s.catalog(root, path, 1))
			result, err := b.Open(context.Background(), URLRequest{URL: "http://example.invalid/", Generation: 1})
			s.Require().NoError(err)
			s.Equal("browser.desktop", result.BrowserID)
			s.Require().Len(result.Diagnostics, 1)
			report := s.capture(reportPath)
			s.Equal([]string{"remaining", "http://example.invalid/"}, report.Args)
			s.finish(report, release)
		})
	}
}

func (s *BrowserSuite) TestLiveRemovalReinstallAndPrivateCommandInvalidation() {
	_, environment, _, _ := s.fixture()
	path := strings.TrimPrefix(environment[0], "PATH=")
	root := filepath.Join(path, "applications")
	s.writeBrowser(root, "browser.desktop", "app ordinary %u", browserMIME+browserPrivate)
	b := NewBrowsers(environment)
	defer b.Close()
	updates := make(chan BrowserSnapshot, 32)
	live := StartLive(context.Background(), CatalogConfig{Roots: []string{root}, Path: path}, func(update Update) {
		b.Update(update.Snapshot)
		updates <- b.Snapshot()
	})
	defer live.Close()
	next := func() BrowserSnapshot {
		select {
		case update := <-updates:
			return update
		case <-time.After(5 * time.Second):
			s.FailNow("live browser update did not arrive")
			return BrowserSnapshot{}
		}
	}
	initial := next()
	s.Require().Len(initial.Choices, 1)
	s.True(initial.Choices[0].Private)
	s.Require().NoError(os.Remove(filepath.Join(root, "browser.desktop")))
	live.Refresh()
	removed := next()
	s.Empty(removed.Choices)
	s.Greater(removed.Generation, initial.Generation)
	s.writeBrowser(root, "browser.desktop", "app changed %u", browserMIME+
		strings.ReplaceAll(browserPrivate, "private %u", "private"))
	live.Refresh()
	var reinstalled BrowserSnapshot
	s.Require().Eventually(func() bool {
		reinstalled = next()
		return len(reinstalled.Choices) == 1
	}, 5*time.Second, time.Millisecond)
	s.False(reinstalled.Choices[0].Private)
	s.Greater(reinstalled.Generation, removed.Generation)
	_, err := b.Open(context.Background(), URLRequest{URL: "https://example.invalid/", Generation: initial.Generation})
	s.ErrorContains(err, "stale")
}
