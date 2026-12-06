package product

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/notes"
)

type notesSettingsSuite struct{ suite.Suite }

func TestNotesSettingsSuite(t *testing.T) { suite.Run(t, new(notesSettingsSuite)) }

func (s *notesSettingsSuite) TestShorteningRequiresDecisionAndRetainsCommittedChoice() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "rx-notes-settings-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	seedShortcutOnboardingDismissed(s.T(), filepath.Join(root, "DATA"))
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	note, err := store.Save(ctx, notes.Note{Content: "# Retention fixture"})
	s.Require().NoError(err)
	_, err = store.SoftDelete(ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(ctx, "UPDATE notes SET deleted_ms=? WHERE id=?",
			time.Now().UTC().Add(-8*24*time.Hour).UnixMilli(), note.ID)
		return updateErr
	}))
	s.Require().NoError(data.Close(ctx))
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(notesSettingsDriver)...)
	s.Require().NoError(Run([]string{"notes-settings-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	data, err = datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	defer func() { s.NoError(data.Close(ctx)) }()
	store, err = notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	policy, err := store.Retention(ctx)
	s.Require().NoError(err)
	s.Zero(policy)
	_, err = store.GetDeleted(ctx, note.ID)
	s.ErrorIs(err, notes.ErrNotFound)
}

const notesSettingsDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        function choice() { return settingsWindow.find("settings-notes-retention", settingsWindow.contentItem) }
        function fail(message) {
            running = false; console.error("Notes Settings stage " + stage + ": " + message); Qt.exit(90 + stage)
        }
        function select(index) { choice().activated(index) }
        onTriggered: {
            if (++ticks > 300) { fail("timeout: " + notesInfo.retentionError); return }
            switch (stage) {
            case 0:
                if (!window.visible || !shortcutStartupResolved || !notesInfo.retentionReady) return
                openSettingsFromCommand()
                settingsWindow.requestNavigation({action: "route", route: {page: "notes", anchor: "notes-retention"}})
                stage++; break
            case 1:
                if (!choice() || !choice().activeFocus) return
                if (choice().currentIndex !== 1) { fail("wrong default policy"); return }
                select(0); stage++; break
            case 2:
                if (!confirmationActive) return
                if (notesInfo.retentionDays !== 30) { fail("policy committed before consent"); return }
                confirmationDialog.item.resolve("cancelled"); stage++; break
            case 3:
                if (confirmationActive || notesInfo.retentionBusy) return
                if (notesInfo.retentionDays !== 30 || choice().currentIndex !== 1) {
                    fail("cancel did not retain the committed choice"); return
                }
                if (!choice().activeFocus) return
                select(2); stage++; break
            case 4:
                if (notesInfo.retentionBusy || notesInfo.retentionDays !== 90) return
                select(0); stage++; break
            case 5:
                if (!confirmationActive) return
                confirmationDialog.item.resolve("confirmed"); stage++; break
            case 6:
                if (notesInfo.retentionBusy || notesInfo.retentionDays !== 7) return
                select(3); stage++; break
            case 7:
                if (notesInfo.retentionBusy || notesInfo.retentionDays !== 0) return
                running = false; Qt.quit(); break
            }
        }
    }
}
`
