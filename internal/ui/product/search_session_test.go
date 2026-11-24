package product

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/usage"
)

type searchSessionSuite struct{ suite.Suite }

func TestSearchSessionSuite(t *testing.T) { suite.Run(t, new(searchSessionSuite)) }

func (s *searchSessionSuite) TestQueryResetAndRetainedBrowsing() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-session-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	config := filepath.Join(root, "CONFIG", "runix")
	s.Require().NoError(os.MkdirAll(config, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(config, "config.json"),
		[]byte(`{"shortcut_onboarding_dismissed":true}`), 0o600))
	applications := filepath.Join(root, "DATA", "applications")
	s.Require().NoError(os.MkdirAll(applications, 0o700))
	for index := range 240 {
		entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Session %02d\nExec=/bin/true\n", index)
		s.Require().NoError(os.WriteFile(filepath.Join(applications, fmt.Sprintf("session-%02d.desktop", index)),
			[]byte(entry), 0o600))
	}
	store, err := usage.Open(context.Background(), usage.Environment{StateHome: filepath.Join(root, "STATE")})
	s.Require().NoError(err)
	for _, index := range []int{239, 0} {
		_, err = store.SetFavorite(context.Background(), launchable.Identity{
			ProviderID: "desktop", ItemID: fmt.Sprintf("session-%02d.desktop", index),
		}, true)
		s.Require().NoError(err)
	}
	for _, index := range []int{238, 237} {
		s.Require().NoError(store.Increment(context.Background(), usage.SuccessEvent{
			Identity: launchable.Identity{ProviderID: "desktop", ItemID: fmt.Sprintf("session-%02d.desktop", index)},
			UnixMS:   100,
		}))
	}
	s.Require().NoError(store.Close(context.Background()))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(searchSessionDriver)...)
	s.Require().NoError(Run([]string{"search-session-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
}

const searchSessionDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var saved: null
        function fail(message) {
            console.error("Search session regression at stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function retained(list) {
            return window.searchInfo.selected_id === saved.id
                && Math.abs(list.view.contentY - saved.y) < 1
        }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            const result = window.searchContext ? window.searchContext.children.find(
                child => child.objectName === "search-results") : null
            const rows = result ? result.item : null
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !rows) return
                if (window.searchInfo.count !== 243) return
                // Startup publications preserve an early provider's viewport; reveal the fixture explicitly.
                rows.select(0)
                const initial = rows.view.itemAtIndex(0)
                if (!initial || !initial.pinned || initial.title !== "Session 239") return
                if (initial.homeSection !== "Favorites") { fail("missing favorite header"); return }
                if (rows.delegateCount >= 40) { fail("home instantiated the full catalog"); return }
                window.searchContext.submitQuery("Session")
                stage++
                break
            case 1:
                if (window.searchInfo.loading || window.searchInfo.count !== 200) return
                const searched = rows.view.itemAtIndex(0)
                if (!searched) return
                if (searched.homeSection) { fail("search retained home sections"); return }
                rows.select(12)
                rows.view.contentY = rows.view.originY + 800
                saved = {id: window.searchInfo.selected_id, y: rows.view.contentY,
                    generation: window.searchInfo.generation,
                    queryRevision: window.searchInfo.query_revision}
                rows.command("icons-stats")
                window.searchContext.submitQuery("Session")
                if (!retained(rows) || window.searchInfo.generation !== saved.generation
                        || window.searchInfo.query_revision !== saved.queryRevision) {
                    fail("publication or same text changed browsing"); return
                }
                rows.command("icons-refresh")
                stage++
                break
            case 2:
                if (!retained(rows)) { fail("icon model reset moved viewport or selection"); return }
                window.toggleActions()
                if (!actionPanel.item.opened) { fail("Actions did not open"); return }
                actionPanel.item.close()
                window.historyOpen = true
                stage++
                break
            case 3:
                window.backFromHistory()
                stage++
                break
            case 4:
                if (!retained(rows)) { fail("nested return lost browsing"); return }
                window.searchContext.submitQuery("session ")
                if (Math.abs(rows.view.contentY - rows.view.originY) > 1) {
                    fail("committed query did not reset viewport synchronously"); return
                }
                stage++
                break
            case 5:
                if (window.searchInfo.loading) return
                if (window.searchInfo.selected_index !== 0
                        || Math.abs(rows.view.contentY - rows.view.originY) > 1) {
                    fail("normalization-equivalent edit did not choose first result at top"); return
                }
                rows.select(15)
                window.searchContext.submitQuery("")
                stage++
                break
            case 6:
                if (window.searchInfo.loading) return
                if (window.searchInfo.count !== 243) { fail("clear did not restore full home"); return }
                const home = rows.view.itemAtIndex(0)
                if (!home) return
                if (home.title !== "Session 239" || home.homeSection !== "Favorites") {
                    fail("clear lost committed favorite order"); return
                }
                if (window.searchInfo.selected_index !== 0
                        || Math.abs(rows.view.contentY - rows.view.originY) > 1) {
                    fail("clear did not choose first result at top"); return
                }
                window.searchContext.submitQuery("   ")
                stage++
                break
            case 7:
                if (window.searchInfo.loading) return
                if (window.searchInfo.count !== 243 || window.searchInfo.selected_index !== 0
                        || Math.abs(rows.view.contentY - rows.view.originY) > 1) {
                    fail("whitespace query did not form home at the beginning"); return
                }
                window.searchContext.submitQuery("zzzzzzzzzzzzzz")
                stage++
                break
            case 8:
                if (window.searchInfo.loading) return
                if (window.searchInfo.selected_id || window.contextActions.some(
                        action => action.id === "primary") || rows.view.contentY !== rows.view.originY) {
                    fail("empty completion retained entity or scroll target"); return
                }
                Qt.quit()
            }
        }
    }
}
`
