package markdown_test

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"runix/internal/ui/appearanceview"
	"runix/internal/ui/shared"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type SharedMarkdownComponentsSuite struct{ suite.Suite }

func TestSharedMarkdownComponentsSuite(t *testing.T) {
	suite.Run(t, new(SharedMarkdownComponentsSuite))
}

func (s *SharedMarkdownComponentsSuite) TestSharedMarkdownComponents() {
	t := s.T()
	const childEnv = "RUNIX_MARKDOWN_COMPONENT_QT_TEST"
	if os.Getenv(childEnv) != t.Name() {
		executable, err := os.Executable()
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		command := exec.CommandContext(
			ctx, executable, "-test.run=^TestSharedMarkdownComponentsSuite$", "-test.timeout=10s",
		)
		command.Env = append(os.Environ(), childEnv+"="+t.Name())
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
		t.Log(strings.TrimSpace(string(output)))
		return
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("QT_QUICK_BACKEND", "software")
	t.Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	app := qt.NewQApplication([]string{"markdown-components-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := appearanceview.Install(engine)
	require.NoError(t, err)
	require.NoError(t, shared.Install(engine))
	defer func() {
		engine.Delete()
		appearance.Delete()
	}()

	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
Window {
    id: root
    visible: true
    width: 720
    height: 640
    property string outcome: ""
    Item {
        id: host
        anchors.fill: parent
    }
    Component.onCompleted: {
        const editor = runixMarkdownEditorComponent.createObject(host, {
            text: "select me", width: 680, height: 240
        })
        editor.sourceEditor.select(0, 6)
        editor.wrapSelection("**", "**")
        const formatted = editor.text
        const selectionStart = editor.sourceEditor.selectionStart
        const selectionEnd = editor.sourceEditor.selectionEnd
        editor.sourceEditor.undo()
        const undone = editor.text

        function continuation(text) {
            editor.text = text
            editor.sourceEditor.cursorPosition = text.length
            const handled = editor.continueList({modifiers: Qt.NoModifier})
            return {handled: handled, text: editor.text}
        }
        const unordered = continuation("- item")
        const ordered = continuation("2. item")
        const task = continuation("- [x] done")
        const empty = continuation("- ")

        editor.text = "- item"
        editor.sourceEditor.cursorPosition = editor.text.length
        editor.readOnly = true
        const readOnlyList = editor.continueList({modifiers: Qt.NoModifier})
        editor.readOnly = false

        const firstView = runixMarkdownViewComponent.createObject(host, {
            text: "# Preview one", ownerID: "owner-one", width: 320, height: 120
        })
        const secondView = runixMarkdownViewComponent.createObject(host, {
            text: "# Preview two", ownerID: "owner-two", width: 320, height: 120
        })
        firstView.updateRenderedHTML()
        secondView.updateRenderedHTML()
        const firstHTML = firstView.renderedHTML
        const secondHTML = secondView.renderedHTML
        const previewsIndependent = firstView.rendered && secondView.rendered
            && firstHTML.indexOf("Preview one") >= 0
            && secondHTML.indexOf("Preview two") >= 0
            && firstView.renderedHTML === firstHTML
            && firstView.renderedHTML !== secondView.renderedHTML

        const codeView = runixMarkdownViewComponent.createObject(host, {
            text: "    " + "long_code_word ".repeat(20) + "line-end", width: 160, height: 200
        })

        editor.text = "alpha beta"
        editor.sourceEditor.insert(5, "!")
        editor.sourceEditor.select(0, 6)
        editor.preview = true
        Qt.callLater(function() {
            const previewSourceRetained = editor.text === "alpha! beta"
            const previewList = editor.continueList({modifiers: Qt.NoModifier})
            editor.preview = false
            Qt.callLater(function() {
                const modeStateRetained = editor.text === "alpha! beta"
                    && editor.sourceEditor.selectionStart === 0
                    && editor.sourceEditor.selectionEnd === 6
                editor.sourceEditor.undo()
                const tail = codeView.document.positionToRectangle(codeView.document.length - 1)
                const codeWrapWithinWidth = tail.x + tail.width <= codeView.width
                    && tail.y > codeView.document.font.pixelSize
                root.outcome = JSON.stringify({
                    formatted: formatted,
                    selectionStart: selectionStart,
                    selectionEnd: selectionEnd,
                    undone: undone,
                    unordered: unordered,
                    ordered: ordered,
                    task: task,
                    empty: empty,
                    readOnlyList: readOnlyList,
                    previewsIndependent: previewsIndependent,
                    codeWrapWithinWidth: codeWrapWithinWidth,
                    previewSourceRetained: previewSourceRetained,
                    previewList: previewList,
                    modeStateRetained: modeStateRetained,
                    undoAcrossMode: editor.text
                })
            })
        })
    }
}`))

	var outcome string
	for range 20 {
		qt.QCoreApplication_ProcessEvents()
		roots := engine.RootObjects()
		if len(roots) == 1 {
			outcome = roots[0].Property("outcome").ToString()
			if outcome != "" {
				break
			}
		}
	}
	require.NotEmpty(t, outcome)
	require.Contains(t, outcome, `"formatted":"**select** me"`)
	require.Contains(t, outcome, `"selectionStart":2`)
	require.Contains(t, outcome, `"selectionEnd":8`)
	require.Contains(t, outcome, `"undone":"select me"`)
	require.Contains(t, outcome, `"unordered":{"handled":true,"text":"- item\n- "}`)
	require.Contains(t, outcome, `"ordered":{"handled":true,"text":"2. item\n3. "}`)
	require.Contains(t, outcome, `"task":{"handled":true,"text":"- [x] done\n- [ ] "}`)
	require.Contains(t, outcome, `"empty":{"handled":true,"text":""}`)
	require.Contains(t, outcome, `"readOnlyList":false`)
	require.Contains(t, outcome, `"previewsIndependent":true`)
	require.Contains(t, outcome, `"codeWrapWithinWidth":true`)
	require.Contains(t, outcome, `"previewSourceRetained":true`)
	require.Contains(t, outcome, `"previewList":false`)
	require.Contains(t, outcome, `"modeStateRetained":true`)
	require.Contains(t, outcome, `"undoAcrossMode":"alpha beta"`)
}
