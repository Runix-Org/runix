package product

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/browserpreference"
	"runix/internal/calculatormanual"
	"runix/internal/desktop"
	"runix/internal/notifications"
	"runix/internal/usage"
)

// Private test executables record handoffs instead of opening any real browser.
func init() {
	if os.Getenv("RUNIX_HELP_FIXTURE") != "1" {
		return
	}
	switch filepath.Base(os.Args[0]) {
	case "xdg-mime":
		// #nosec G703 -- The parent test supplies owner-private fixture paths.
		if err := os.WriteFile(os.Getenv("RUNIX_HELP_LOOKUP"), []byte("started"), 0o600); err != nil {
			os.Exit(3)
		}
		if release := os.Getenv("RUNIX_HELP_RELEASE"); release != "" {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				// #nosec G703 -- The parent test supplies an owner-private release marker.
				if _, err := os.Stat(release); err == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
		fmt.Println("b.desktop")
		os.Exit(0)
	case "browser-helper":
		data, _ := json.Marshal(os.Args[1:])
		// #nosec G703 -- The parent test supplies the owner-private handoff report path.
		file, err := os.OpenFile(os.Getenv("RUNIX_HELP_REPORT"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			os.Exit(3)
		}
		_, err = file.Write(append(data, '\n'))
		_ = file.Close()
		if err != nil {
			os.Exit(4)
		}
		os.Exit(0)
	}
}

type calculatorHelpSuite struct{ suite.Suite }

func TestCalculatorHelpSuite(t *testing.T) { suite.Run(t, new(calculatorHelpSuite)) }

func (s *calculatorHelpSuite) fixture(blockLookup, brokenDefault bool) (*manualHelp, string, string, string) {
	s.T().Helper()
	root := s.T().TempDir()
	binary, err := os.Executable()
	s.Require().NoError(err)
	for _, name := range []string{"browser-helper", "xdg-mime"} {
		s.Require().NoError(os.Symlink(binary, filepath.Join(root, name)))
	}
	report, lookup, release := filepath.Join(root, "handoffs"), filepath.Join(root, "lookup"), ""
	if blockLookup {
		release = filepath.Join(root, "release")
	}
	catalog := filepath.Join(root, "applications")
	s.Require().NoError(os.Mkdir(catalog, 0o700))
	for _, id := range []string{"a", "b"} {
		entry := "[Desktop Entry]\nType=Application\nName=" + id + "\nExec=browser-helper " + id +
			" %u\nMimeType=x-scheme-handler/http;\n"
		if id == "a" && brokenDefault {
			entry += "Path=" + filepath.Join(root, "missing-working-directory") + "\n"
		}
		s.Require().NoError(os.WriteFile(filepath.Join(catalog, id+".desktop"), []byte(entry), 0o600))
	}
	environment := []string{
		"PATH=" + root, "RUNIX_HELP_FIXTURE=1", "RUNIX_HELP_REPORT=" + report,
		"RUNIX_HELP_LOOKUP=" + lookup, "RUNIX_HELP_RELEASE=" + release,
	}
	browsers := desktop.NewBrowsers(environment)
	s.T().Cleanup(browsers.Close)
	snapshot, err := desktop.Discover(s.T().Context(), desktop.CatalogConfig{Roots: []string{catalog}, Path: root}, 1)
	s.Require().NoError(err)
	browsers.Update(snapshot)
	durable := testPreferenceStore(s.T(), filepath.Join(root, "data"), usage.Environment{StateHome: root})
	preference, err := browserpreference.Open(s.T().Context(), durable)
	s.Require().NoError(err)
	publisher := notifications.New()
	s.T().Cleanup(publisher.Close)
	h := &manualHelp{
		server: &calculatormanual.Server{}, browsers: browsers, preference: preference, publisher: publisher,
	}
	s.T().Cleanup(h.stop)
	return h, report, lookup, release
}

func (s *calculatorHelpSuite) handoffs(path string, count int) [][]string {
	s.T().Helper()
	var rows [][]string
	s.Require().Eventually(func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		rows = nil
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var row []string
			if json.Unmarshal([]byte(line), &row) != nil {
				return false
			}
			rows = append(rows, row)
		}
		return len(rows) == count
	}, 2*time.Second, time.Millisecond)
	return rows
}

func (s *calculatorHelpSuite) idle(h *manualHelp) {
	s.T().Helper()
	s.Require().Eventually(func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return !h.pending
	}, 2*time.Second, time.Millisecond)
}

func (s *calculatorHelpSuite) TestCommittedDefaultReuseAndSystemFallback() {
	h, report, lookup, _ := s.fixture(false, false)
	s.Require().NoError(h.preference.Save(s.T().Context(), "a.desktop"))
	s.True(h.open())
	s.idle(h)
	rows := s.handoffs(report, 1)
	s.Require().Len(rows[0], 2)
	s.Equal("a", rows[0][0])
	s.NoFileExists(lookup)
	address, err := url.Parse(rows[0][1])
	s.Require().NoError(err)
	s.Equal("http", address.Scheme)
	s.Equal("127.0.0.1", address.Hostname())
	s.Empty(address.RawQuery)
	s.Empty(address.Fragment)
	client := &http.Client{Timeout: time.Second}
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, address.String(), nil)
	s.Require().NoError(err)
	response, err := client.Do(request)
	s.Require().NoError(err)
	data, err := io.ReadAll(response.Body)
	s.Require().NoError(response.Body.Close())
	s.Require().NoError(err)
	s.Equal(http.StatusOK, response.StatusCode)
	s.Contains(string(data), "<title>Calculator</title>")
	s.Require().NoError(h.preference.Save(s.T().Context(), "removed.desktop"))
	s.True(h.open())
	s.idle(h)
	rows = s.handoffs(report, 2)
	s.Equal([]string{"b", address.String()}, rows[1], "same server, system-default fallback, no pin/private intent")
	s.FileExists(lookup)
	service, ok := h.publisher.(*notifications.Service)
	s.Require().True(ok)
	s.Empty(service.Snapshot())
	h.stop()
	s.False(h.open())
	response, err = client.Do(request)
	if response != nil {
		s.NoError(response.Body.Close())
	}
	s.Error(err, "quit closes the help listener")
}

func (s *calculatorHelpSuite) TestPendingHelpRejectsDuplicateAndShutdownCancelsLookup() {
	h, report, lookup, release := s.fixture(true, false)
	s.True(h.open())
	s.Require().Eventually(func() bool { _, err := os.Stat(lookup); return err == nil }, time.Second, time.Millisecond)
	s.False(h.open())
	s.Require().NoError(os.WriteFile(release, []byte("continue"), 0o600))
	s.idle(h)
	rows := s.handoffs(report, 1)
	s.Equal("b", rows[0][0])
	s.Require().NoError(os.Remove(release))
	s.Require().NoError(os.Remove(lookup))
	s.True(h.open())
	s.Require().Eventually(func() bool { _, err := os.Stat(lookup); return err == nil }, time.Second, time.Millisecond)
	h.stop()
	s.False(h.open())
	service, ok := h.publisher.(*notifications.Service)
	s.Require().True(ok)
	s.Empty(service.Snapshot())
	s.Len(s.handoffs(report, 1), 1)
}

func (s *calculatorHelpSuite) TestSubmittedFailureDoesNotRetryAndLaterClickIsAllowed() {
	h, report, _, _ := s.fixture(false, true)
	s.Require().NoError(h.preference.Save(s.T().Context(), "a.desktop"))
	s.True(h.open())
	s.idle(h)
	s.NoFileExists(report, "b must not open after submitting the broken a route")
	service, ok := h.publisher.(*notifications.Service)
	s.Require().True(ok)
	entries := service.Snapshot()
	s.Require().Len(entries, 1)
	s.Equal("Could not open Calculator help", entries[0].Title)
	s.Contains(entries[0].Message, "General Settings")
	s.Require().NoError(h.preference.Save(s.T().Context(), "b.desktop"))
	s.True(h.open())
	s.idle(h)
	s.Equal("b", s.handoffs(report, 1)[0][0])
}

func (s *calculatorHelpSuite) TestServerFailurePreservesExplicitRetry() {
	h, report, _, _ := s.fixture(false, false)
	s.Require().NoError(h.server.Close())
	s.True(h.open())
	s.idle(h)
	s.NoFileExists(report)
	service, ok := h.publisher.(*notifications.Service)
	s.Require().True(ok)
	entries := service.Snapshot()
	s.Require().Len(entries, 1)
	s.Contains(entries[0].Message, "Ordinary calculations still work")
	s.True(h.open(), "a failed attempt does not leave help busy")
	s.idle(h)
}
