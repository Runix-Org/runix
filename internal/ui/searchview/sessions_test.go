package searchview

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync/atomic"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/search"
	"runix/internal/ui/icons"
)

type collectionSessionSuite struct{ suite.Suite }

func TestCollectionSessionSuite(t *testing.T) {
	const child = "RUNIX_COLLECTION_SESSION_TEST"
	if os.Getenv(child) != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		command := exec.CommandContext(
			t.Context(), executable, "-test.run=^TestCollectionSessionSuite$", "-test.timeout=5s",
		)
		command.Env = append(os.Environ(), child+"=1")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("isolated Qt test: %v\n%s", err, output)
		}
		return
	}
	suite.Run(t, new(collectionSessionSuite))
}

func (s *collectionSessionSuite) TestNestedSessionsRestoreTargetsAndRejectCoveredCaptures() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"collection-session-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	var scope atomic.Value
	var activations []Activation
	adapter, err := Install(engine, func(_ context.Context, query string) []search.Record {
		current, _ := scope.Load().(launchable.Scope)
		prefix := 0
		if current == launchable.ScopeApplications {
			prefix = 1
		}
		if current == launchable.ScopeCommands {
			prefix = 2
		}
		if current == launchable.ScopeShortcuts {
			prefix = 3
		}
		return []search.Record{
			{ID: fmt.Sprintf("%d:first", prefix), Title: query + " first"},
			{ID: fmt.Sprintf("%d:second", prefix), Title: query + " second"},
		}
	}, func(value Activation) { activations = append(activations, value) }, icons.New(nil, nil))
	s.Require().NoError(err)
	adapter.SetSessionScopeHandler(func(value launchable.Scope) { scope.Store(value) })
	defer func() {
		adapter.Stop()
		engine.Delete()
		adapter.Delete()
	}()
	engine.LoadData([]byte(collectionSessionDriver))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
	s.Require().Len(activations, 1, "only the current restored scoped target may activate")
	s.Equal(launchable.ScopeCommands, activations[0].Scope)
	s.Equal("working commands", activations[0].Query)
	s.Equal("2:second", activations[0].Record.ID)
}

const collectionSessionDriver = `import QtQuick
Item {
    id: root
    property string outcome: "pending"
    property var bridge: null
    property var info: bridge ? JSON.parse(bridge.snapshot) : ({loading: true})
    property int stage: 0
    property var oldTarget: null
    property var commandTarget: null
    function send(value) { bridge.send(value) }
    function finish(message) { outcome = message; Qt.quit() }
    Repeater {
        model: searchState
        delegate: Item {
            required property string snapshot
            required property var model
            function send(value) { model.command = JSON.stringify(value) }
            Component.onCompleted: root.bridge = this
        }
    }
    Timer {
        interval: 5
        running: true
        repeat: true
        onTriggered: {
            if (!root.bridge || root.info.loading) return
            const info = root.info
            switch (root.stage++) {
            case 0:
                root.send({op: "session", id: "root", scope: "all"})
                root.send({op: "query", text: "root query"})
                break
            case 1:
                root.send({op: "select", index: 1})
                root.oldTarget = {op: "activate", id: root.info.selected_id,
                    generation: root.info.applied_generation}
                root.send({op: "session", id: "commands", scope: "commands"})
                root.send(root.oldTarget)
                break
            case 2:
                if (info.query !== "" || info.scope !== "commands") {
                    root.finish("new command collection inherited caller input"); return
                }
                root.send({op: "query", text: "working commands"})
                break
            case 3:
                root.send({op: "select", index: 1})
                root.commandTarget = {op: "activate", id: root.info.selected_id,
                    generation: root.info.applied_generation}
                root.send({op: "session", id: "applications", scope: "applications"})
                root.send(root.commandTarget)
                break
            case 4:
                if (info.query !== "" || info.scope !== "applications") {
                    root.finish("nested collection inherited command input"); return
                }
                root.send({op: "query", text: "application query"})
                break
            case 5:
                root.send({op: "retire-session", id: "applications"})
                root.send({op: "session", id: "commands", scope: "commands"})
                break
            case 6:
                if (info.query !== "working commands" || info.selected_id !== "2:second") {
                    root.finish("command caller query or selection lost"); return
                }
                root.send(root.commandTarget)
                root.send({op: "activate", id: info.selected_id, generation: info.applied_generation})
                root.send({op: "retire-session", id: "commands"})
                root.send({op: "session", id: "root", scope: "all"})
                break
            case 7:
                if (info.query !== "root query" || info.selected_id !== "0:second") {
                    root.finish("root caller query or selection lost"); return
                }
                root.send({op: "session", id: "applications", scope: "applications"})
                break
            case 8:
                if (info.query !== "" || info.selected_id !== "1:first") {
                    root.finish("retired collection retained stale state"); return
                }
                root.send({op: "session", id: "shortcuts", scope: "shortcuts"})
                break
            case 9:
                if (info.query !== "" || info.scope !== "shortcuts" || info.selected_id !== "3:first") {
                    root.finish("new shortcut collection inherited input or used another scope"); return
                }
                root.send(root.commandTarget)
                root.send({op: "query", text: "shortcut query"})
                break
            case 10:
                root.send({op: "select", index: 1})
                root.send({op: "session", id: "root", scope: "all"})
                break
            case 11:
                root.send({op: "session", id: "shortcuts", scope: "shortcuts"})
                break
            case 12:
                if (info.query !== "shortcut query" || info.selected_id !== "3:second") {
                    root.finish("shortcut caller query or identity lost"); return
                }
                root.finish("ok")
            }
        }
    }
    Timer {
        interval: 2000
        running: true
        onTriggered: root.finish("timeout")
    }
}`
