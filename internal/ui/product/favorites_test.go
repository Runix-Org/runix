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

type favoritesSuite struct{ suite.Suite }

func TestFavoritesSuite(t *testing.T) { suite.Run(t, new(favoritesSuite)) }

func (s *favoritesSuite) TestCommittedActionsPreserveTargetAndUsage() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-favorites-")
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
	identity := func(index int) launchable.Identity {
		return launchable.Identity{ProviderID: "desktop", ItemID: fmt.Sprintf("fixture-%d.desktop", index)}
	}
	for index := range 8 {
		entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=Fixture %d\nExec=/bin/true\n", index)
		s.Require().NoError(os.WriteFile(filepath.Join(applications, identity(index).ItemID), []byte(entry), 0o600))
	}
	ctx := context.Background()
	env := usage.Environment{StateHome: filepath.Join(root, "STATE")}
	store, err := usage.Open(ctx, env)
	s.Require().NoError(err)
	durable := testPreferenceStore(s.T(), filepath.Join(root, "DATA"), env)
	for _, index := range []int{99, 7} {
		_, err = durable.SetFavorite(ctx, identity(index), true)
		s.Require().NoError(err)
	}
	for index := range 6 {
		s.Require().NoError(store.Increment(ctx, usage.SuccessEvent{Identity: identity(index), UnixMS: 100}))
	}
	before, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Require().NoError(store.Close(ctx))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(favoritesDriver)...)
	s.Require().NoError(Run([]string{"favorites-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	store, err = usage.Open(ctx, env)
	s.Require().NoError(err)
	defer store.Close(ctx)
	order, err := durable.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{identity(99), identity(7), identity(0)}, order)
	after, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(before, after, "pin operations must not change launch counts or dates")
}

const favoritesDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var captured: null
        property var saved: null
        function fail(message) { console.error("Favorites stage " + stage + ": " + message); Qt.exit(71 + stage) }
        function selectTitle(rows, title) {
            for (let i = 0; i < rows.view.count; ++i) {
                rows.view.positionViewAtIndex(i, ListView.Beginning)
                rows.view.forceLayout()
                const row = rows.view.itemAtIndex(i)
                if (row && row.rowTitle === title) { rows.select(i); return true }
            }
            return false
        }
        function invoke(id) {
            const descriptor = window.contextActions.find(value => value.id === id)
            if (!descriptor || !descriptor.enabled || descriptor.busy) return false
            actionPanel.item.open()
            return actionPanel.item.invoke(descriptor) && !actionPanel.item.opened
        }
        onTriggered: {
            if (++ticks > 250) { fail("timed out"); return }
            if (!window.searchContext || window.searchInfo.loading || !window.favoriteInfo.known) return
            const result = window.searchContext.children.find(child => child.objectName === "search-results")
            const rows = result ? result.item : null
            if (!rows) return
            switch (stage) {
            case 0:
                if (!selectTitle(rows, "Fixture 0")) return
                saved = {id: window.searchInfo.selected_id}
                captured = window.contextActions.find(value => value.id === "pin")
                window.searchContext.submitQuery("Fixture")
                if (window.dispatchContextAction(captured, captured.context)) { fail("stale pin executed"); return }
                stage++; break
            case 1:
                if (!selectTitle(rows, "Fixture 0")) return
                saved.order = window.searchInfo.row_ids.slice()
                saved.query = window.searchInfo.query
                captured = window.contextActions.find(value => value.id === "pin")
                if (!invoke("pin")) { fail("pin did not close and dispatch"); return }
                if (window.dispatchContextAction(captured, captured.context)) { fail("duplicate pin accepted"); return }
                stage++; break
            case 2:
                if (window.favoriteInfo.pending || !window.searchInfo.selected_pinned) return
                if (window.searchInfo.selected_id !== saved.id || window.searchInfo.query !== saved.query
                        || JSON.stringify(window.searchInfo.row_ids) !== JSON.stringify(saved.order)) {
                    fail("pin changed search target or ranking"); return
                }
                if (!invoke("unpin")) { fail("search unpin unavailable"); return }
                stage++; break
            case 3:
                if (window.favoriteInfo.pending || window.searchInfo.selected_pinned) return
                window.searchContext.submitQuery("")
                stage++; break
            case 4:
                if (!selectTitle(rows, "Fixture 0")) return
                if (rows.view.itemAtIndex(window.searchInfo.selected_index).presentationData.section` +
	` !== "Suggestions") {
                    fail("unpin did not return to Suggestions"); return
                }
                if (!invoke("pin")) { fail("home pin unavailable"); return }
                stage++; break
            case 5:
                if (window.favoriteInfo.pending || !window.searchInfo.selected_pinned) return
                if (window.searchInfo.selected_id !== saved.id || window.searchInfo.selected_index !== 1) {
                    fail("home pin lost target or append order"); return
                }
                const row = rows.view.itemAtIndex(1)
                if (!row || row.presentationData.section !== "Favorites"
                        || !row.presentationData.accessories.some(value => value.kind === "icon"` +
	` && value.name === "pin")
                        || row.y < rows.view.contentY || row.y + row.height > rows.view.contentY + rows.view.height) {
                    fail("moved favorite not revealed"); return
                }
                if (!selectTitle(rows, "Fixture 5")
                        || rows.view.itemAtIndex(window.searchInfo.selected_index).presentationData.section` +
	` !== "Suggestions") {
                    fail("Suggestion vacancy not filled"); return
                }
                Qt.quit()
            }
        }
    }
}
`
