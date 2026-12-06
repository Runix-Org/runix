package product

import (
	"bytes"
	"context"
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

func (s *notesProductSuite) TestDraftAutosaveSearchOpeningAndQuitFlush() {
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
	config := filepath.Join(root, "CONFIG", "runix")
	s.Require().NoError(os.MkdirAll(config, 0o700))
	s.Require().NoError(os.WriteFile(
		filepath.Join(config, "config.json"), []byte(`{"shortcut_onboarding_dismissed":true}`), 0o600,
	))
	seedData, err := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	seedStore, err := notes.Open(context.Background(), seedData, nil)
	s.Require().NoError(err)
	other, err := seedStore.Save(context.Background(), notes.Note{Content: "# Other private note\npreview fixture"})
	s.Require().NoError(err)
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
	s.Equal("# Work note\nbodyonlytoken\nquit flush", note.Content)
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
        function source() { return notesPanel.item ? notesPanel.item.focusControl : null }
        function fail(message) {
            running = false; console.error("Notes stage " + stage + ": " + message); Qt.exit(80 + stage)
        }
        onTriggered: {
            if (++ticks > 300) {
                fail("timeout: screen=" + currentScreen.type + " visible=" + window.visible
                     + " startup=" + shortcutStartupResolved + " loading=" + searchInfo.loading
                     + " notes=" + !!notesPanel.item + " error=" + notesInfo.error); return
            }
            switch (stage) {
            case 0:
                if (!window.visible || !shortcutStartupResolved || searchInfo.loading || !notesPanel.item) return
                requestNotesCommand("notes-create"); stage++; break
            case 1:
                if (currentScreen.type !== "notes-editor" || !notesInfo.id) return
                if (!source() || !source().activeFocus) return
                requestScreenExit(currentScreen.id); stage++; break
            case 2:
                if (currentScreen.type !== "search" || launchInfo.busy) return
                requestNotesCommand("notes-create"); stage++; break
            case 3:
                if (currentScreen.type !== "notes-editor" || !notesInfo.id || !source()) return
                noteID = notesInfo.id
                source().insert(0, "# Work note\nbodyonlytoken")
                stage++; break
            case 4:
                if (notesInfo.state !== "clean" || Number(notesInfo.revision) < 1) return
                if (!rejectedChecked) {
                    rejectedChecked = true
                    source().insert(source().length, ("x".repeat(79) + "\n").repeat(13108))
                    stage = 14
                    return
                }
                savedCursor = 5
                source().cursorPosition = savedCursor
                if (!source().canUndo) { fail("autosave cleared native Undo"); return }
                notesPanel.item.dispatch("mode")
                stage++; break
            case 5:
                if (notesPanel.item.inspect().mode !== "preview") return
                notesPanel.item.dispatch("mode"); stage++; break
            case 6:
                if (notesPanel.item.inspect().mode !== "edit" || !source().activeFocus) return
                if (source().cursorPosition !== savedCursor || !source().canUndo) {
                    fail("mode lost cursor or Undo"); return
                }
                requestScreenExit(currentScreen.id); stage++; break
            case 7:
                if (currentScreen.type !== "search" || launchInfo.busy) return
                searchContext.submitQuery("bodyonlytoken"); stage++; break
            case 8:
                if (searchInfo.loading || searchInfo.query !== "bodyonlytoken") return
                if ((searchInfo.row_ids || []).length) { fail("body leaked into Root search"); return }
                requestNotesCommand("notes-search"); stage++; break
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
                source().insert(source().length,"\nquit flush")
                stage++; break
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
                if (notesInfo.state !== "save_error") return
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
                if (launchInfo.busy) return
                running = false
                Qt.quit()
                break
            }
        }
    }
}
`
