package markdown

import (
	"runtime"
	"strconv"
	"strings"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
)

type HighlighterSuite struct{ suite.Suite }

func TestHighlighterSuite(t *testing.T) { suite.Run(t, new(HighlighterSuite)) }

func (s *HighlighterSuite) TestAttachesToQMLPlainTextDocument() {
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"markdown-highlighter-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	defer engine.Delete()

	source := "# Heading\n**bold** and *italic* [link](https://example.com)\n" +
		"````go\n**literal**\n~~~\nfenced-word\n```\nlonger-fence\n````\n`*code span*` and \\*escaped*"
	qmlSource := "import QtQuick\nimport QtQuick.Controls\n" +
		"Window { visible: true; width: 800; height: 600; property alias sourceEditor: editor; " +
		"TextArea { id: editor; anchors.fill: parent; text: " + strconv.Quote(source) +
		" } Component.onCompleted: " +
		"runixMarkdownBridge.setData(runixMarkdownBridge.index(0, 0), editor, Qt.UserRole + 1) }"
	s.Require().NoError(Install(engine))
	engine.LoadData([]byte(qmlSource))
	roots := engine.RootObjects()
	s.Require().Len(roots, 1)
	root := roots[0]
	editor := root.Property("sourceEditor")
	qt.QCoreApplication_ProcessEvents()
	qt.QCoreApplication_ProcessEvents()

	for _, test := range []struct {
		name   string
		text   string
		flag   int
		absent int
	}{
		{name: "heading", text: "Heading", flag: 1},
		{name: "strong", text: "bold", flag: 1},
		{name: "emphasis", text: "italic", flag: 2},
		{name: "link", text: "link", flag: 4},
		{name: "fenced code", text: "fenced-word", flag: 8},
		{name: "short fence does not close longer fence", text: "longer-fence", flag: 8},
		{name: "inline code shields emphasis", text: "code span", flag: 8, absent: 2},
		{name: "escaped emphasis", text: "escaped", absent: 2},
	} {
		s.Run(test.name, func() {
			position := strings.Index(source, test.text)
			s.Require().GreaterOrEqual(position, 0)
			flags := formatFlagsVariant(editor, position)
			if test.flag != 0 {
				s.NotZero(flags&test.flag, "QTextLayout format flags at %d", position)
			}
			if test.absent != 0 {
				s.Zero(flags&test.absent, "unexpected QTextLayout format flags at %d", position)
			}
		})
	}
}
