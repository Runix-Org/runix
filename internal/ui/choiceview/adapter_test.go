package choiceview

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"runix/internal/choices"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/shared"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type AdapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

func runQtTestSubprocess(t *testing.T) bool {
	t.Helper()
	const childEnv = "RUNIX_CHOICEVIEW_QT_TEST"
	if os.Getenv(childEnv) == t.Name() {
		return false
	}
	executable, err := os.Executable()
	require.NoError(t, err)
	pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(t.Name()), "/", "$"+string(os.PathSeparator)+"^") + "$"
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run="+pattern, "-test.timeout=10s", "-test.v")
	command.Env = append(os.Environ(), childEnv+"="+t.Name())
	output, err := command.CombinedOutput()
	require.NoError(t, err, "%s", output)
	t.Log(strings.TrimSpace(string(output)))
	return true
}

func (s *AdapterSuite) TestSnapshotFilterAndValidatedChoose() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	app := qt.NewQApplication([]string{"choiceview-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := appearanceview.Install(engine)
	s.Require().NoError(err)
	s.Require().NoError(shared.Install(engine))
	selected := ""
	selections := 0
	adapter, err := Install(engine, "choiceState", []choices.Item{
		{ID: "en", Name: "English", Code: "en", Group: "Priority", Available: true},
		{ID: "off", Name: "Unavailable", Group: "Providers", Available: false, Reason: "Not admitted"},
		{ID: "ru", Name: "Russian", Code: "ru", Available: true},
	}, func(item choices.Item) { selected = item.ID; selections++ })
	s.Require().NoError(err)
	defer func() {
		engine.Delete()
		adapter.Delete()
		appearance.Delete()
	}()
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: root
    visible: true
    width: 400
    height: 300
    property string outcome: "unfinished"
    property var submit: null
    property var picker: null
    property var current: ({})
    Loader { id: editor; sourceComponent: runixTextFieldComponent; width: 200 }
    Repeater {
        model: choiceState
        delegate: Item {
            Binding { target: root; property: "current"; value: JSON.parse(model.snapshot) }
            Component.onCompleted: root.submit = command => { model.command = JSON.stringify(command) }
        }
    }
    Component.onCompleted: {
        picker = runixSearchableChoiceComponent.createObject(root.contentItem, {contextKey: "fixture"})
        picker.snapshot = Qt.binding(() => root.current)
        picker.filterRequested.connect(query => root.submit({action: "filter", query: query}))
        picker.chosen.connect((id, generation) => root.submit({action: "choose", id: id, generation: generation}))
    }
    Timer {
        interval: 60
        running: true
        repeat: true
        property int stage: 0
        onTriggered: {
            if (stage++ === 0) {
                editor.item.forceActiveFocus()
                root.picker.open()
                root.picker.searchFieldItem.text = "en"
                return
            }
            if (root.current.query !== "en" || root.current.rows.length !== 1
                    || root.current.rows[0].id !== "en" || root.current.commits !== 0) {
                root.outcome = "Filtering committed or published the wrong choices"; Qt.quit(); return
            }
            root.submit({action: "choose", id: "off", generation: "1"})
            root.submit({action: "choose", id: "ru", generation: "1"})
            root.submit({action: "choose", id: "en", generation: "stale"})
            root.picker.invoke("en", "1")
            root.submit({action: "choose", id: "en", generation: "1"})
            root.outcome = !root.picker.opened && editor.item.activeFocus && root.current.commits === 1
                && root.current.chosen_id === "en" ? "ok" : "Invalid or repeated choice was accepted"
            Qt.quit()
        }
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
	s.Equal("en", selected)
	s.Equal(1, selections)
	adapter.Replace([]choices.Item{{ID: "ru", Name: "Russian", Code: "ru", Available: true}})
	s.Equal("2", adapter.state.Generation)
	_, accepted := adapter.catalog.Accept("ru", 1)
	s.False(accepted)
}
