package product

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/usage"
)

type aliasSelectionSuite struct{ suite.Suite }

func TestAliasSelectionSuite(t *testing.T) { suite.Run(t, new(aliasSelectionSuite)) }

func (s *aliasSelectionSuite) TestExactAliasKeepsCalculatorAvailableAndLaunchesOnce() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-alias-selection-")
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
	launches := filepath.Join(root, "launches")
	helper := filepath.Join(root, "helper")
	// #nosec G306 -- This private harmless launch fixture must be executable.
	s.Require().NoError(os.WriteFile(helper, []byte("#!/bin/sh\nprintf 'owner\\n' >> '"+launches+"'\n"), 0o700))
	for id, title := range map[string]string{
		"owner": "Unrelated owner", "prefix": "1 to hex", "prefix-only": "Prefix owner",
	} {
		entry := "[Desktop Entry]\nType=Application\nName=" + title + "\nExec=" + helper + "\n"
		s.Require().NoError(os.WriteFile(filepath.Join(applications, id+".desktop"), []byte(entry), 0o600))
	}
	ctx := context.Background()
	store, err := usage.Open(ctx, usage.Environment{StateHome: filepath.Join(root, "STATE")})
	s.Require().NoError(err)
	for id, alias := range map[string]string{
		"owner": "1 to hex", "prefix": "1 to hex extended", "prefix-only": "1 to bin extended",
	} {
		_, err = store.SetAlias(ctx, launchable.Identity{ProviderID: "desktop", ItemID: id + ".desktop"}, alias)
		s.Require().NoError(err)
	}
	s.Require().NoError(store.Close(ctx))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(aliasSelectionDriver)...)
	s.Require().NoError(Run([]string{"alias-selection-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	s.Require().Eventually(func() bool {
		contents, readErr := os.ReadFile(launches)
		return readErr == nil && string(contents) == "owner\n"
	}, time.Second, time.Millisecond)
	store, err = usage.Open(ctx, usage.Environment{StateHome: filepath.Join(root, "STATE")})
	s.Require().NoError(err)
	defer func() { s.NoError(store.Close(ctx)) }()
	statistics, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Len(statistics, 1)
	s.Equal(int64(1), statistics[launchable.Identity{ProviderID: "desktop", ItemID: "owner.desktop"}].Count)
}

const aliasSelectionDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: -1
        property int ticks: 0
        property var events: null
        property bool dispatching: false
        function fail(message, code) {
            running = false
            console.error("Alias selection regression at stage " + stage + ": " + message)
            Qt.exit(code || 80 + stage)
        }
        onTriggered: {
            if (dispatching) return
            dispatching = true
            try {
            if (++ticks > 250) { fail("timed out"); return }
            const search = window.searchContext
            if (!search) return
            switch (stage) {
            case -1:
                if (!window.shortcutStartupResolved || window.searchInfo.loading
                        || window.searchInfo.count !== 6 || !window.visible) return
                events = Qt.createQmlObject('import QtTest; TestEvent {}', search.queryControl)
                search.submitQuery("1 to bin")
                stage++
                break
            case 0:
                if (window.searchInfo.loading || window.calculatorInfo.status !== "ready") return
                if (window.searchInfo.exact_alias_id || window.searchInfo.count !== 1
                        || window.selectedTarget.kind !== "calculator") {
                    fail("prefix alias changed calculator initial selection"); return
                }
                search.submitQuery("1 to hex")
                // Replacement is synchronous: neither the old row nor a provisional card may activate.
                search.activatePrimary({id: "old", generation: 0})
                stage++
                break
            case 1:
                if (window.searchInfo.loading || window.calculatorInfo.status !== "ready") return
                if (!window.searchInfo.exact_alias_id) { fail("missing exact alias", 11); return }
                if (window.searchInfo.selected_id !== window.searchInfo.exact_alias_id) {
                    fail("wrong selected owner", 12); return
                }
                if (window.searchInfo.selected_index !== 0) { fail("wrong selected index", 13); return }
                if (window.searchInfo.count !== 2) { fail("duplicate or missing rows", 14); return }
                if (window.selectedTarget.kind !== "launchable") { fail("calculator stole alias", 15); return }
                if (!window.calculatorInfo.visible) { fail("calculator card removed", 16); return }
                const results = search.children.find(child => child.objectName === "search-results").item
                results.view.forceLayout()
                const owner = results.view.itemAtIndex(0)
                if (!owner || owner.userAlias !== "1 to hex"
                        || owner.badgeGeometry.text !== "1␣to␣hex"
                        || owner.Accessible.description.indexOf("Alias: 1 to hex") < 0) {
                    fail("alias badge lost saved text, visible spaces or accessible description"); return
                }
                search.queryControl.forceActiveFocus()
                events.keyClick(Qt.Key_Up, Qt.NoModifier, 0)
                if (window.selectedTarget.kind !== "calculator") { fail("Up did not select calculator"); return }
                search.observeCalculator()
                search.observeSearch()
                events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
                if (!window.visible || window.searchInfo.query !== "1 to hex" || window.launchInfo.busy) {
                    fail("manual calculator Copy launched or reset the query"); return
                }
                stage++
                break
            case 2:
                search.observeSearch()
                search.observeCalculator()
                if (window.selectedTarget.kind !== "calculator") { fail("publication stole manual selection"); return }
                events.keyClick(Qt.Key_Down, Qt.NoModifier, 0)
                events.keyClick(Qt.Key_Down, Qt.NoModifier, 0)
                if (window.selectedTarget.kind !== "launchable" || window.searchInfo.selected_index !== 1) {
                    fail("manual navigation did not reach other row"); return
                }
                search.observeSearch()
                search.observeCalculator()
                if (window.searchInfo.selected_index !== 1) { fail("alias forced selection back"); return }
                search.submitQuery("1")
                search.submitQuery("1  to hex")
                search.activatePrimary({id: "old", generation: 0})
                stage++
                break
            case 3:
                if (window.searchInfo.loading || window.calculatorInfo.status !== "ready") return
                if (window.selectedTarget.kind !== "launchable"
                        || window.searchInfo.selected_id !== window.searchInfo.exact_alias_id) {
                    fail("rapid normalization-equivalent replacement lost alias priority"); return
                }
                search.queryControl.forceActiveFocus()
                events.keyClick(Qt.Key_Return, Qt.NoModifier, 0)
                stage++
                break
            case 4:
                if (window.visible || window.launchInfo.busy) return
                running = false
                events.destroy()
                Qt.quit()
            }
            } finally {
                dispatching = false
            }
        }
    }
}
`
