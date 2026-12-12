package product

import (
	"context"
	"path/filepath"

	"runix/internal/datadb"
	"runix/internal/notes"
)

func (s *settingsWindowSuite) TestCompactionKeepsDirtyNotesInMemory() {
	root := s.runSettingsWindow(storageDirtyFlushDriver)
	if root == "" {
		return
	}
	s.assertStorageNote(root, "storageflushmarker", "# Storage flush\nstorageflushmarker")
}

func (s *settingsWindowSuite) TestFailedNotesFlushBlocksCompactionAndRetainsSource() {
	root := s.runSettingsWindow(storageFailedFlushDriver)
	if root == "" {
		return
	}
	s.assertStorageNote(root, "storagefailurebase", "# Storage failure\nstoragefailurebase")
}

func (s *settingsWindowSuite) assertStorageNote(root, query, content string) {
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	defer func() { s.NoError(data.Close(ctx)) }()
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	rows, err := store.Search(ctx, notes.SearchRequest{Query: query}, nil)
	s.Require().NoError(err)
	s.Require().Len(rows, 1)
	note, err := store.Get(ctx, rows[0].ID)
	s.Require().NoError(err)
	s.Equal(content, note.Content)
}

const storageDirtyFlushDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: null
        function source() { return notesPanel.item ? notesPanel.item.sourceEditor : null }
        function fail(message) {
            console.error("Storage dirty flush stage " + stage + ": " + message); Qt.exit(80 + stage)
        }
        onTriggered: {
            if (++ticks > 500) { fail("timed out"); return }
            switch (stage) {
			case 0:
				if (!window.visible || !shortcutStartupResolved || searchInfo.loading || !notesPanel.item) return
				requestSettingsRoute("storage"); settings = settingsWindow; stage++; break
			case 1:
				if (!settings.visible || settings.page !== "storage" || !settings.storageInfo.statsReady) return
				requestNotesCommand("notes-create"); stage++; break
			case 2:
				if (currentScreen.type !== "notes-editor" || notesInfo.state !== "clean" || !source()) return
				source().insert(0, "# Storage flush\nstorageflushmarker")
				notesPanel.item.titleEditor.text = "Compaction"
				notesPanel.item.dispatch("save")
				stage++; break
			case 3:
				if (notesInfo.busy || notesInfo.state !== "clean") return
				source().insert(source().length, "\nunsaved during compaction")
				stage++; break
			case 4:
				if (notesInfo.state === "clean") {
					fail("draft unexpectedly saved before maintenance admission"); return
				}
				const action = settings.contextActions.find(value => value.id === "compact")
				if (!action || !action.enabled) return
				settings.toggleActions()
				if (!settings.actionsPanel || !settings.actionsPanel.opened
						|| !settings.actionsPanel.invoke(action)) return
				stage++; break
			case 5:
				if (!confirmationActive) return
				if (decisionHost !== settings) { fail("decision opened in the wrong window"); return }
				confirmationDialog.item.confirmControl.clicked(); stage++; break
			case 6:
				if (settings.storageInfo.busy || !settings.storageInfo.feedback) return
				if (settings.storageInfo.error) { fail("compaction failed: " + settings.storageInfo.error); return }
				if (!notesInfo.dirty || settings.dataEditingPaused` +
	` || !source().text.endsWith("unsaved during compaction")) {
					fail("compaction lost draft or edit admission was not restored"); return
				}
				source().undo()
				Qt.exit(0); break
			}
        }
    }
}`

const storageFailedFlushDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property var settings: null
        function source() { return notesPanel.item ? notesPanel.item.sourceEditor : null }
        function fail(message) {
            console.error("Storage failed flush stage " + stage + ": " + message); Qt.exit(100 + stage)
        }
        onTriggered: {
            if (++ticks > 700) { fail("timed out"); return }
            switch (stage) {
            case 0:
                if (!window.visible || !shortcutStartupResolved || searchInfo.loading || !notesPanel.item) return
                requestNotesCommand("notes-create"); stage++; break
            case 1:
                if (currentScreen.type !== "notes-editor" || notesInfo.state !== "clean" || !source()) return
                source().insert(0, "# Storage failure\nstoragefailurebase")
                notesPanel.item.titleEditor.text = "Failure"
                notesPanel.item.dispatch("save")
                stage++; break
            case 2:
                if (notesInfo.busy || notesInfo.state !== "clean") return
                source().insert(source().length, ("oversized-source-line\\n").repeat(60000))
                stage++; break
            case 3:
                if (notesInfo.state !== "save_error") return
                if (notesInfo.source.length <= 1048576 || !source().canUndo) {
                    fail("failed draft or native Undo was lost"); return
                }
                requestSettingsRoute("storage"); settings = settingsWindow; stage++; break
			case 4:
				if (!settings.visible || settings.page !== "storage" || !settings.storageInfo.statsReady) return
				const action = settings.contextActions.find(value => value.id === "compact")
				if (!action) return
				if (!action.enabled) {
					if (settings.storageInfo.busy || confirmationActive || notesInfo.state !== "save_error"
							|| notesInfo.source.length <= 1048576) {
						fail("maintenance gate did not preserve the rejected Notes draft"); return
					}
					Qt.exit(0); break
				}
				settings.toggleActions()
				if (!settings.actionsPanel || !settings.actionsPanel.opened
						|| !settings.actionsPanel.invoke(action)) return
				stage++; break
            case 5:
                if (!confirmationActive) return
                confirmationDialog.item.confirmControl.clicked(); stage++; break
            case 6:
                if (settings.storageInfo.busy || settings.storageInfo.errorOperation !== "compact") return
                if (!settings.storageInfo.error || notesInfo.state !== "save_error"
                        || notesInfo.source.length <= 1048576 || settings.dataEditingPaused) {
                    fail("failed flush did not block compaction and preserve the draft"); return
                }
                if (settings.storageInfo.status.LastSuccess
                        && settings.storageInfo.status.LastSuccess !== "0001-01-01T00:00:00Z") {
                    fail("compaction ran despite the failed Notes flush"); return
                }
                Qt.exit(0); break
            }
        }
    }
}`
