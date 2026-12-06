package product

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/usage"
)

type highlightsSuite struct{ suite.Suite }

func TestHighlightsSuite(t *testing.T) { suite.Run(t, new(highlightsSuite)) }

func (s *highlightsSuite) TestChosenEvidenceRendersSafelyAndClearsOnReplacement() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-highlights-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", filepath.Join(root, "DATA"))
	s.T().Setenv("XDG_CONFIG_DIRS", filepath.Join(root, "CONFIG"))
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	config := filepath.Join(root, "CONFIG", "runix")
	s.Require().NoError(os.MkdirAll(config, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(config, "config.json"),
		[]byte(`{"shortcut_onboarding_dismissed":true}`), 0o600))
	applications := filepath.Join(root, "DATA", "applications")
	s.Require().NoError(os.MkdirAll(applications, 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(applications, "evidence.desktop"),
		[]byte("[Desktop Entry]\nType=Application\nName=界 😀 Literal <b>Alpha & Omega</b>\nExec=/bin/true\n"), 0o600))
	store := testPreferenceStore(s.T(), filepath.Join(root, "DATA"),
		usage.Environment{StateHome: filepath.Join(root, "STATE")})
	_, err = store.SetAlias(context.Background(), launchable.Identity{
		ProviderID: "desktop", ItemID: "evidence.desktop",
	}, "Alpha saved alias")
	s.Require().NoError(err)
	original := document
	defer func() { document = original }()
	trimmed := bytes.TrimSpace(original)
	body := append(append([]byte(nil), trimmed[:len(trimmed)-1]...), []byte(highlightsDriver+"\n}")...)
	document = body
	s.Require().NoError(Run([]string{"highlights-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
}

const highlightsDriver = `
    Timer {
        interval: 20
        running: true
        repeat: true
        property int stage: 0
        property int ticks: 0
        property var retainedRow: null
        property string evidenceKey: ""
        function fail(message) {
            running = false
            console.error("Highlight regression: " + message)
            Qt.exit(81)
        }
        onTriggered: {
            if (++ticks > 250) {
                fail("timed out at stage " + stage + ": " + JSON.stringify(window.searchInfo)); return
            }
            const result = window.searchContext ? window.searchContext.children.find(
                child => child.objectName === "search-results") : null
            const rows = result ? result.item : null
            if (!rows || window.searchInfo.loading) return
            if (stage === 0) {
                window.searchContext.submitQuery("Alpha")
                stage = 1
                return
            }
            if (stage === 1) {
                if (window.searchInfo.loading || window.searchInfo.count !== 1) return
                rows.view.forceLayout()
                const inspection = rows.inspect()
                const row = inspection.visible_rows.find(item => item.title.indexOf("Literal") >= 0)
                if (!row) return
                const badge = row.presentation.badges[0]
                if (!row.title_ranges.length || !badge.ranges.length
                        || row.title_ranges[0].start !== 16 || row.title_ranges[0].end !== 21
                        || badge.ranges[0].start !== 0 || badge.ranges[0].end !== 5
                        || row.title !== "界 😀 Literal <b>Alpha & Omega</b>"
                        || row.accessible_title !== row.title
                        || row.rendered_title.indexOf("&lt;b&gt;") < 0
                        || row.rendered_title.indexOf("<b>Alpha</b>") < 0
                        || row.rendered_title.indexOf("&amp;") < 0) {
                    fail("actual highlighted title was not safely rendered: " + JSON.stringify(row)); return
                }
                if (badge.text.indexOf("␣") < 0 || badge.rendered_text.indexOf("<b>alpha</b>") < 0
                        || row.height !== rows.rowHeight || row.title_width <= 0) {
                    fail("alias highlight or row geometry changed: " + JSON.stringify(row)); return
                }
                evidenceKey = row.key
                retainedRow = rows.view.itemAtIndex(row.index)
                window.searchContext.submitQuery("Omega")
                stage = 2
                return
            }
            if (stage === 2) {
                if (window.searchInfo.loading) return
                const row = rows.inspect().visible_rows.find(item => item.title.indexOf("Literal") >= 0)
                if (!row) return
                if (rows.view.itemAtIndex(row.index) !== retainedRow) {
                    fail("surviving result was recreated while filtering"); return
                }
                if (row.title_ranges.length !== 1 || row.rendered_title.indexOf("<b>Omega</b>") < 0
                        || row.rendered_title.indexOf("<b>Alpha</b>") >= 0) {
                    fail("query replacement retained stale evidence"); return
                }
                window.searchContext.submitQuery("")
                stage = 3
                return
            }
            if (stage === 3) {
                if (window.searchInfo.loading) return
                const index = window.searchInfo.row_ids.indexOf(evidenceKey)
                if (index < 0) { fail("clear removed the evidence record"); return }
                rows.view.positionViewAtIndex(index, ListView.Contain)
                rows.view.forceLayout()
                const row = rows.inspect().visible_rows.find(item => item.title.indexOf("Literal") >= 0)
                if (row && (row.title_ranges.length || row.presentation.badges[0].ranges.length
                        || row.rendered_title !== row.title)) {
                    fail("home projection retained highlights: " + JSON.stringify(row)); return
                }
                if (!row) return
                window.searchContext.submitQuery("Alpha")
                stage = 4
                return
            }
            if (stage === 4) {
                if (window.searchInfo.loading) return
                const row = rows.inspect().visible_rows.find(item => item.title.indexOf("Literal") >= 0)
                if (!row) return
                if (!row.title_ranges.length || row.height !== rows.rowHeight) {
                    fail("recycled delegate did not receive replacement evidence"); return
                }
                Qt.quit()
            }
        }
    }
`
