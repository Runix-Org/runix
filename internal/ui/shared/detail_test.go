package shared_test

import (
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/shared"
	"runix/internal/uitest"
)

type DetailSuite struct{ suite.Suite }

func TestDetailSuite(t *testing.T) { suite.Run(t, new(DetailSuite)) }

func (s *DetailSuite) TestDetailTextLayoutCopyAndFocus() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"detail-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(err)
	s.Require().NoError(shared.Install(engine))
	defer func() { engine.Delete(); appearance.Delete() }()

	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: root
    visible: true
    width: 280
    height: 190
    property string outcome: "unfinished"
    property int copyCount: 0
    property string copiedValue: ""
    property string copiedID: ""
    property real reservedBefore: 0
    property var events: null
    property var detail: null
    property var emptySection: null
    property var section: null
    property var field: null
    function finish(message) { outcome = message; Qt.quit() }
    Button { text: "Host action"; y: 150 }
    Component.onCompleted: {
        events = Qt.createQmlObject('import QtTest; TestEvent {}', root.contentItem)
        detail = runixDetailViewComponent.createObject(root.contentItem, {width: 250, height: 140})
        emptySection = runixDetailSectionComponent.createObject(detail.contentItem, {heading: "Omitted"})
        section = runixDetailSectionComponent.createObject(detail.contentItem, {
            width: detail.contentItem.width, heading: "Source"
        })
        field = runixDetailTextComponent.createObject(section.contentItem, {
            width: section.contentItem.width,
            text: "raw/path/with-no-breaks-0123456789\nsecond exact line",
            label: "Path",
            copyEnabled: true,
            valueID: "fixture/path"
        })
        field.copyRequested.connect(function(value, valueID) {
            root.copyCount++
            root.copiedValue = value
            root.copiedID = valueID
        })
        for (let i = 0; i < 4; i++) {
            runixDetailTextComponent.createObject(detail.contentItem, {
                width: detail.contentItem.width,
                text: "Additional long detail content " + i + "\nsecond line"
            })
        }
        reservedBefore = field.reservedCopyWidth
        detail.initialFocus()
    }
    Timer {
        interval: 60
        running: true
        repeat: true
        property int stage: -1
        onTriggered: {
            if (stage++ === -1) {
                events.mouseMove(root.contentItem, root.width - 1, root.height - 1, 0)
                return
            }
            if (stage === 1) {
                if (!root.detail || !root.field || !root.emptySection) { root.finish("components missing"); return }
                if (root.emptySection.height !== 0 || root.emptySection.implicitHeight !== 0) {
                    root.finish("empty section occupies layout space"); return
                }
                if (!root.section.visible || root.section.height <= root.field.height) {
                    root.finish("populated section or heading is missing"); return
                }
                if (root.field.editor.text !== root.field.text) { root.finish("editor changed raw text"); return }
                if (root.field.editor.text !== "raw/path/with-no-breaks-0123456789\nsecond exact line") {
                    root.finish("multiline source text changed"); return
                }
                if (root.field.editor.lineCount < 2) { root.finish("multiline text did not wrap"); return }
                if (root.field.editor.height < root.field.editor.contentHeight) {
                    root.finish("editor clips its complete text"); return
                }
                if (root.field.editor.activeFocus) { root.finish("informational value received initial focus"); return }
                if (!root.detail.focusControl.activeFocus) { root.finish("neutral scroll focus missing"); return }
                events.keyClick(Qt.Key_PageDown, Qt.NoModifier, 0)
                if (root.detail.focusControl.contentY <= 0) {
                    root.finish("neutral focus did not scroll overflowing content"); return
                }
                root.detail.initialFocus()
                if (root.field.copyRevealed) {
                    root.finish("copy target unexpectedly revealed before Tab"); return
                }
                events.keyClick(Qt.Key_Tab, Qt.NoModifier, 0)
                if (!root.field.copyControl.activeFocus || !root.field.copyControl.visible) {
                    root.finish("Tab did not skip value or reveal copy target"); return
                }
                root.field.editor.forceActiveFocus()
                root.field.editor.cursorPosition = 0
                const oldY = root.detail.focusControl.contentY
                const oldCursor = root.field.editor.cursorPosition
                events.keyClick(Qt.Key_Down, Qt.NoModifier, 0)
                if (root.detail.focusControl.contentY !== oldY
                        || root.field.editor.cursorPosition === oldCursor) {
                    root.finish("native text navigation did not take priority over scrolling"); return
                }
                root.field.editor.select(0, 4)
                events.keyClick(Qt.Key_Tab, Qt.NoModifier, 0)
                if (!root.field.copyControl.activeFocus || root.field.editor.selectionStart !== 0
                        || root.field.editor.selectionEnd !== 4) {
                    root.finish("Tab from selected value did not reach copy without losing selection"); return
                }
                root.reservedBefore = root.field.reservedCopyWidth
                root.field.copyControl.forceActiveFocus()
                return
            }
            if (stage === 2) {
                if (!root.field.copyControl.activeFocus || !root.field.copyControl.visible) {
                    root.finish("focused copy target stayed hidden: focus=" + root.field.copyControl.activeFocus
                        + ", visible=" + root.field.copyControl.visible + ", active=" + root.activeFocusItem); return
                }
                if (root.reservedBefore !== root.field.reservedCopyWidth) {
                    root.finish("reserved copy width changed"); return
                }
                root.field.editor.forceActiveFocus()
                events.mouseClick(root.field.copyControl, root.field.copyControl.width / 2,
                    root.field.copyControl.height / 2, Qt.LeftButton, Qt.NoModifier, 0)
                return
            }
            if (stage === 3) {
                if (root.copyCount !== 1 || root.copiedValue !== root.field.text
                        || root.copiedID !== "fixture/path") {
                    root.finish("copy request lost raw value or identity"); return
                }
                if (!root.field.editor.activeFocus || root.field.editor.selectedText !== "raw/") {
                    root.finish("pointer copy stole focus or changed native selection"); return
                }
                root.field.text = ""
                return
            }
            if (stage === 4) {
                if (root.section.visible || root.section.height !== 0) {
                    root.finish("section kept empty heading or spacing"); return
                }
                root.finish("ok")
            }
        }
    }
    Timer { interval: 3000; running: true; onTriggered: root.finish("timeout") }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
}
