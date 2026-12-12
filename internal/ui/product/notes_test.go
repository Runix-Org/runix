package product

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/notes"
	"runix/internal/usage"
)

type notesProductSuite struct{ suite.Suite }

func TestNotesProductSuite(t *testing.T) { suite.Run(t, new(notesProductSuite)) }

func (s *notesProductSuite) TestExplicitSaveRecentSearchAndGuardedExit() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "rx-notes-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_FORCE_STDERR_LOGGING", "1")
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	seedShortcutOnboardingDismissed(s.T(), filepath.Join(root, "DATA"))
	seedData, err := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	seedStore, err := notes.Open(context.Background(), seedData, nil)
	s.Require().NoError(err)
	other, err := seedStore.Save(context.Background(), notes.Note{
		Title: "Other private note", Content: "preview fixture",
	})
	s.Require().NoError(err)
	s.Require().NoError(seedData.Write(context.Background(), func(tx *sql.Tx) error {
		_, createErr := tx.ExecContext(context.Background(), `CREATE TRIGGER reject_note BEFORE INSERT ON notes
			WHEN NEW.title = 'Rejected' BEGIN SELECT RAISE(ABORT, 'save blocked'); END`)
		return createErr
	}))
	s.Require().NoError(seedData.Close(context.Background()))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(notesProductDriver)...)
	s.Require().NoError(Run([]string{"notes-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	defer func() { s.NoError(data.Close(ctx)) }()
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	rows, err := store.Search(ctx, notes.SearchRequest{Query: "bodyonlytoken"}, nil)
	s.Require().NoError(err)
	s.Require().Len(rows, 1, "blank draft must not create another row")
	note, err := store.Get(ctx, rows[0].ID)
	s.Require().NoError(err)
	s.Equal("Independent title", note.Title)
	s.Equal("# Work note\nbodyonlytoken\nsaved on exit", note.Content)
	s.Equal(int64(2), note.Revision)
	recent, err := store.Search(ctx, notes.SearchRequest{Section: "Recent"}, nil)
	s.Require().NoError(err)
	s.Require().Len(recent, 2)
	s.Equal(note.ID, recent[0].ID)
	state, err := usage.Open(ctx, usage.Environment{StateHome: filepath.Join(root, "STATE")})
	s.Require().NoError(err)
	defer func() { s.NoError(state.Close(ctx)) }()
	counts, err := state.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), counts[launchable.Identity{ProviderID: "note", ItemID: note.ID}].Count,
		"preview and returning to an active editor do not count as another opening")
	s.Zero(counts[launchable.Identity{ProviderID: "note", ItemID: other.ID}].Count,
		"loading another note's preview must not count as opening it")
}

const notesProductDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property string noteID: ""
        property int savedCursor: 0
        property bool rejectedChecked: false
        function source() { return notesPanel.item ? notesPanel.item.sourceEditor : null }
        function title() { return notesPanel.item ? notesPanel.item.titleEditor : null }
        property real editorHeight: 0
        property real scrollPosition: 0
        function fillsDocument(view) {
            const top = view.mapToItem(window.contentItem, 0, 0)
            const bottom = view.mapToItem(window.contentItem, view.width, view.height)
            return top.x === 0 && bottom.x === window.contentItem.width
                && bottom.y === window.contentItem.height - contextFooter.item.footerHeight
        }
        property int draftTicks: 0
        function fail(message) {
            running = false; console.error("Notes stage " + stage + ": " + message); Qt.exit(80 + stage)
        }
        onTriggered: {
            if (++ticks > 300) {
                fail("timeout: screen=" + currentScreen.type + " visible=" + window.visible
                     + " startup=" + shortcutStartupResolved + " loading=" + searchInfo.loading
                     + " state=" + notesInfo.state + " busy=" + notesInfo.busy + " error=" + notesInfo.error); return
            }
            switch (stage) {
            case 0:
                if (!window.visible || !shortcutStartupResolved || searchInfo.loading || !notesPanel.item) return
                if (!requestNotesCommand("notes-create")) return
                stage = 33; break
            case 33:
                if (currentScreen.type !== "notes-editor" || !notesInfo.id || launchInfo.busy) return
                if (!title() || !title().activeFocus) return
                requestScreenExit(currentScreen.id); stage = 34; break
            case 34:
                if (currentScreen.type !== "search" || launchInfo.busy || notesInfo.busy) return
                searchContext.submitQuery("Search Notes"); stage = 35; break
            case 35:
                if (searchInfo.loading || searchInfo.query !== "Search Notes" || !searchInfo.activation_enabled) return
                if (!requestNotesCommand("notes-search")) return
                stage = 32; break
            case 32:
                if (currentScreen.type !== "notes-list" || notesInfo.busy || launchInfo.busy) return
                if (notesInfo.rows.length !== 1) { fail("missing initial Recent"); return }
                if (!notesPanel.item.dispatch("create")) return
                stage = 1; break
            case 1:
                if (currentScreen.type !== "notes-editor" || !notesInfo.id) return
                if (!title() || !title().activeFocus) return
                requestScreenExit(currentScreen.id); stage = 20; break
            case 20:
                if (currentScreen.type !== "notes-list" || notesInfo.busy || launchInfo.busy) return
                if (notesInfo.rows.length !== 1) { fail("blank draft was saved"); return }
                if (!notesPanel.item.dispatch("create")) return
                stage = 3; break
            case 3:
                if (currentScreen.type !== "notes-editor" || !notesInfo.id || !source()) return
                noteID = notesInfo.id
                source().insert(0, "# Work note\nbodyonlytoken")
                title().text = "   "
                notesPanel.item.dispatch("mode")
                stage = 21; break
            case 21:
                if (draftTicks++ < 30) return
                if (notesInfo.revision || !notesInfo.dirty || notesPanel.item.inspect().mode !== "preview") {
                    fail("preview or debounce saved draft"); return
                }
                notesPanel.item.dispatch("save"); stage++; break
            case 22:
                if (notesInfo.busy || !notesInfo.titleError || !title().activeFocus) return
                if (notesInfo.revision || notesPanel.item.inspect().mode !== "edit") {
                    fail("invalid title was accepted"); return
                }
                title().text = "Rejected"
                requestScreenExit(currentScreen.id); stage = 28; break
            case 28:
                if (!confirmationActive || !confirmationDialog.item.discardControl) return
                confirmationDialog.item.confirmControl.clicked(); stage++; break
            case 29:
                if (confirmationActive || notesInfo.busy || notesInfo.state !== "save_error") return
                if (currentScreen.type !== "notes-editor" || notesInfo.revision || !notesInfo.dirty
                        || title().text !== "Rejected" || source().text !== "# Work note\nbodyonlytoken") {
                    fail("failed exit save lost the draft"); return
                }
                title().text = "Independent title"
                source().forceActiveFocus()
                notesPanel.item.dispatch("save")
                notesPanel.item.dispatch("save")
                stage = 4; break
            case 4:
                if (notesInfo.busy || notesInfo.state !== "clean" || Number(notesInfo.revision) < 1) return
                if (notesInfo.dirty || notesInfo.revision !== 1) { fail("duplicate save"); return }
                if (!rejectedChecked) {
                    rejectedChecked = true
                    source().insert(source().length, ("x".repeat(79) + "\n").repeat(13108))
                    stage = 14
                    return
                }
                source().forceActiveFocus()
                const viewport = notesPanel.item.sourceViewport
                if (!fillsDocument(viewport)) { fail("unused document gutter"); return }
                editorHeight = viewport.height
                scrollPosition = viewport.contentY
                contextFooter.item.notificationEntry = {id: 42, action_revision: 1, severity: "info",
                    title: "Overlay", message: "Details"}
                stage = 36; break
            case 36:
                const footer = contextFooter.item
                const status = footer.statusControl
                const view = notesPanel.item.sourceViewport
                if (!footer.notificationPresented || status.mapToItem(view, 0, status.height).y !== view.height
                        || view.height !== editorHeight || view.contentY !== scrollPosition || !source().activeFocus) {
                    fail("notification displaced editor or took focus"); return
                }
                footer.notificationEntry = null
                stage = 37; break
            case 37:
                const idle = notesPanel.item.sourceViewport
                if (!fillsDocument(idle) || idle.height !== editorHeight
                        || idle.contentY !== scrollPosition || !source().activeFocus) {
                    fail("dismissal changed editor geometry or focus"); return
                }
                savedCursor = 5
                source().cursorPosition = savedCursor
                if (!source().canUndo) { fail("save cleared native Undo"); return }
                notesPanel.item.dispatch("mode")
                stage = 5; break
            case 5:
                if (notesPanel.item.inspect().mode !== "preview") return
                const preview = notesPanel.item.focusControl
                if (!fillsDocument(preview) || preview.height !== editorHeight) {
                    fail("preview changed document bounds"); return
                }
                notesPanel.item.dispatch("mode"); stage++; break
            case 6:
                if (notesPanel.item.inspect().mode !== "edit" || !source().activeFocus) return
                if (source().cursorPosition !== savedCursor || !source().canUndo) {
                    fail("mode lost cursor or Undo"); return
                }
                requestScreenExit(currentScreen.id); stage++; break
            case 7:
                if (currentScreen.type !== "notes-list" || launchInfo.busy || notesInfo.busy) return
                const first = notesInfo.rows[0]
                if (!first || first.id !== noteID || first.section !== "Recent" || first.title !== "Independent title"
                        || notesInfo.rows.filter(row => row.id === noteID).length !== 1) {
                    fail("first save was not first in Recent exactly once"); return
                }
                requestScreenExit(currentScreen.id); stage = 23; break
            case 23:
                if (currentScreen.type !== "search" || launchInfo.busy) return
                searchContext.submitQuery("bodyonlytoken"); stage = 8; break
            case 8:
                if (searchInfo.loading || searchInfo.query !== "bodyonlytoken") return
                if ((searchInfo.row_ids || []).length) { fail("body leaked into Root search"); return }
                if (!requestNotesCommand("notes-search")) return
                stage++; break
            case 9:
                if (currentScreen.type !== "notes-list") return
                notesPanel.item.queryEditor.text = "bodyonlytoken"
                notesPanel.item.request("query", {query:"bodyonlytoken"}); stage++; break
            case 10:
                if (notesInfo.busy || notesInfo.query !== "bodyonlytoken" || !(notesInfo.rows || []).length) return
                if (notesInfo.rows[0].id !== noteID) { fail("body search selected another note"); return }
                const panel = notesPanel.item
                const stale = panel.captureTarget(noteID)
                panel.queryEditor.text = ""
                if (panel.openCaptured(stale)) { fail("debouncing query activated an old row"); return }
                panel.request("query", {query:""})
                stage = 17; break
            case 11:
                if (currentScreen.type !== "notes-editor" || notesInfo.id !== noteID || !source()) return
                if (source().text !== "# Work note\nbodyonlytoken") { fail("saved source was not restored"); return }
                if (requestNoteOpen(noteID) && !launchInfo.busy) { fail("active editor reopened"); return }
                if (notesPanel.item.inspect().mode !== "preview") { fail("existing note not in Preview"); return }
                notesPanel.item.dispatch("mode")
                source().insert(source().length,"\nsaved on exit")
                requestScreenExit(currentScreen.id); stage = 24; break
            case 24:
                if (!confirmationActive || !confirmationDialog.item.discardControl) return
                confirmationDialog.item.confirmControl.clicked(); stage = 25; break
            case 25:
                if (confirmationActive || notesInfo.busy || currentScreen.type !== "notes-list") return
                if (!notesPanel.item.dispatch("create")) return
                stage++; break
            case 26:
                if (currentScreen.type !== "notes-editor" || !notesInfo.id || launchInfo.busy) return
                title().text = "Discard me"
                Qt.quit(); stage = 30; break
            case 30:
                if (!confirmationActive || !confirmationDialog.item.discardControl) return
                confirmationDialog.item.cancelControl.clicked(); stage++; break
            case 31:
                if (confirmationActive || notesInfo.busy) return
                if (title().text !== "Discard me" || !notesInfo.dirty) { fail("quit lost draft"); return }
                requestScreenExit(currentScreen.id); stage = 27; break
            case 27:
                if (!confirmationActive || !confirmationDialog.item.discardControl) return
                confirmationDialog.item.discardControl.clicked(); stage = 12; break
            case 17:
                if (notesInfo.busy || notesInfo.acceptedQuery !== "" || notesInfo.rows.length < 2) return
                const other = notesInfo.rows.find(row => row.id !== noteID)
                const captured = notesPanel.item.captureTarget(noteID)
                notesPanel.item.request("select", {id: other.id})
                if (!notesInfo.previewLoading || notesInfo.busy) { fail("preview blocks list input"); return }
                if (!notesPanel.item.openCaptured(captured)) {` +
	` fail("captured opening rejected during preview"); return }
                stage = 11; break
            case 14:
                if (notesInfo.state !== "save_error" || notesInfo.busy) return
                if (notesInfo.source.length !== source().length || !source().canUndo) {
                    fail("rejected edit lost latest source or native Undo"); return
                }
                notesPanel.item.dispatch("create")
                stage = 15
                break
            case 15:
                if (!confirmationActive) return
                if (currentScreen.type !== "notes-editor" || source().length <= 1048576) {
                    fail("rejected source closed without a discard decision"); return
                }
                confirmationDialog.item.resolve("cancelled")
                stage = 16
                break
            case 16:
                if (confirmationActive || notesInfo.busy) return
                source().undo()
                stage = 4
                break
            case 12:
                if (launchInfo.busy || confirmationActive || notesInfo.busy` +
	` || currentScreen.type !== "notes-list") return
                running = false
                Qt.quit()
                break
            }
        }
    }
}
`
