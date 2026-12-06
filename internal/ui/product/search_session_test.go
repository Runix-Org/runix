package product

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	durable := testPreferenceStore(s.T(), filepath.Join(root, "DATA"),
		usage.Environment{StateHome: filepath.Join(root, "STATE")})
	for _, index := range []int{239, 0} {
		_, err = durable.SetFavorite(context.Background(), launchable.Identity{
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
	for index, text := range map[int]string{239: strings.Repeat("界", 64), 238: "two words", 235: "x"} {
		_, err = durable.SetAlias(context.Background(), launchable.Identity{
			ProviderID: "desktop", ItemID: fmt.Sprintf("session-%02d.desktop", index),
		}, text)
		s.Require().NoError(err)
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
        property int homeCount: 0
        function fail(message) {
            running = false
            console.error("Search session regression at stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function retained(list) {
            return window.searchInfo.selected_id === saved.id
                && Math.abs(list.view.contentY - saved.y) < 1
        }
        function contextVisible(rows, index, margin) {
            const first = rows.view.itemAtIndex(Math.max(0, index - margin))
            const last = rows.view.itemAtIndex(Math.min(rows.view.count - 1, index + margin))
            return first && last && first.y >= rows.view.contentY - 0.5
                && last.y + last.height <= rows.view.contentY + rows.view.height + 0.5
        }
        function checkNavigation(rows, margin) {
            const ids = window.searchInfo.row_ids
            for (const index of [0, 1, 2, 3, 4, 5, 6, 5, 4, 3, 2, 1, 0]) {
                rows.view.forceLayout()
                const before = rows.view.contentY
                let alreadyVisible = false
                for (let context = 2; context >= 0; --context) {
                    const first = rows.view.itemAtIndex(Math.max(0, index - context))
                    const last = rows.view.itemAtIndex(Math.min(rows.view.count - 1, index + context))
                    if (first && last && last.y + last.height - first.y <= rows.view.height) {
                        alreadyVisible = contextVisible(rows, index, context)
                        break
                    }
                }
                rows.select(index)
                if (window.searchInfo.selected_id !== ids[index] || !contextVisible(rows, index, margin)) {
                    fail("header context: " + JSON.stringify({index: index, margin: margin,
                        target: window.searchInfo.selected_index, y: rows.view.contentY,
                        origin: rows.view.originY, height: rows.view.height,
                        visible: rows.inspect().visible_rows}))
                    return false
                }
                if (alreadyVisible && Math.abs(rows.view.contentY - before) > 0.5) {
                    fail("preferred region moved: " + JSON.stringify({index: index, margin: margin,
                        before: before, after: rows.view.contentY, origin: rows.view.originY})); return false
                }
            }
            rows.select(rows.view.count - 1)
            rows.move(1)
            if (window.searchInfo.selected_id !== ids[ids.length - 1]
                    || !contextVisible(rows, ids.length - 1, margin)) {
                fail("end navigation lost target/context"); return false
            }
            rows.select(0)
            rows.move(-1)
            if (window.searchInfo.selected_id !== ids[0] || !contextVisible(rows, 0, margin)
                    || rows.view.contentY < rows.view.originY - 0.5) {
                fail("start navigation lost target/context or added whitespace"); return false
            }
            return true
        }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            const result = window.searchContext ? window.searchContext.children.find(
                child => child.objectName === "search-results") : null
            const rows = result ? result.item : null
            switch (stage) {
            case 0:
                if (!window.shortcutStartupResolved || window.searchInfo.loading || !rows) return
                if (window.searchInfo.count < 240) return
                if (window.searchInfo.selected_index !== 0
                        || window.searchInfo.selected_id !== window.searchInfo.row_ids[0]
                        || Math.abs(rows.view.contentY - rows.view.originY) > 0.5) {
                    fail("startup did not select the first row at the beginning"); return
                }
                const initial = rows.view.itemAtIndex(0)
                if (!initial || !initial.presentationData.accessories.some(value => value.kind === "icon"
                        && value.name === "pin") || initial.rowTitle !== "Session 239") return
                if (initial.presentationData.section !== "Favorites") { fail("missing favorite header"); return }
                if (rows.delegateCount >= 40) { fail("home instantiated the full catalog"); return }
                if (!initial.presentationData.badges.length
                        || initial.presentationData.badges[0].text !== "界".repeat(64)) return
                homeCount = window.searchInfo.count
                if (initial.badgeGeometry.width <= 0
                        || initial.badgeGeometry.width > (initial.badgeGeometry.region_width - 8) / 3 + 0.5
                        || initial.height !== rows.rowHeight) {
                    fail("long alias lost its text/width cap or changed row height"); return
                }
                // Five rows plus both compact headers fit, including the first
                // delegate's section-attached extent. Both boundaries must work both ways.
                rows.view.anchors.fill = undefined
                rows.view.anchors.left = rows.view.parent.left
                rows.view.anchors.right = rows.view.parent.right
                rows.view.anchors.top = rows.view.parent.top
                rows.view.height = 5 * rows.rowHeight + 60
                if (!checkNavigation(rows, 2)) return
                rows.view.height = 3 * rows.rowHeight + 30
                if (!checkNavigation(rows, 1)) return
                rows.view.height = rows.rowHeight - 4
                rows.select(4)
                if (window.searchInfo.selected_id !== window.searchInfo.row_ids[4]) {
                    fail("short viewport changed the logical target"); return
                }
                rows.view.anchors.fill = rows.view.parent
                window.searchContext.submitQuery("Session")
                stage++
                break
            case 1:
                if (window.searchInfo.loading || window.searchInfo.count !== 200) return
                const searched = rows.view.itemAtIndex(0)
                if (!searched) return
                if (searched.presentationData.section) { fail("search retained home sections"); return }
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
                if (!window.pushScreen("notifications-history")) { fail("History did not push"); return }
                stage++
                break
            case 3:
                window.requestScreenExit(window.currentScreen.id)
                stage++
                break
            case 4:
                if (!retained(rows)) { fail("nested return lost browsing"); return }
                const adjacent = window.searchInfo.row_ids[13]
                rows.move(1)
                if (window.searchInfo.selected_id !== adjacent || !contextVisible(rows, 13, 2)) {
                    fail("arrow after offscreen browsing did not reveal the adjacent target"); return
                }
                const pendingY = rows.view.contentY
                window.searchContext.submitQuery("session ")
                if (Math.abs(rows.view.contentY - pendingY) > 1) {
                    fail("pending query changed the previous viewport"); return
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
                if (window.searchInfo.count !== homeCount) { fail("clear did not restore full home"); return }
                const home = rows.view.itemAtIndex(0)
                if (!home) return
                if (home.rowTitle !== "Session 239" || home.presentationData.section !== "Favorites") {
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
                if (window.searchInfo.count !== homeCount || window.searchInfo.selected_index !== 0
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
                window.searchContext.submitQuery("Session 239")
                stage++
                break
            case 9:
                if (window.searchInfo.loading) return
                if (window.searchInfo.count !== 1) { fail("missing single-result fixture"); return }
                const onlyID = window.searchInfo.row_ids[0]
                rows.move(1)
                rows.move(-1)
                if (window.searchInfo.selected_id !== onlyID || !contextVisible(rows, 0, 0)
                        || Math.abs(rows.view.contentY - rows.view.originY) > 0.5) {
                    fail("all-fit single result scrolled or lost selection"); return
                }
                Qt.quit()
            }
        }
    }
}
`
