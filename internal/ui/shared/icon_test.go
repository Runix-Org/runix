package shared_test

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/shared"
)

type IconSuite struct{ suite.Suite }

func TestIconSuite(t *testing.T) { suite.Run(t, new(IconSuite)) }

func (s *IconSuite) TestRenderedTintAlphaResizeAndOriginalArtwork() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	s.T().Setenv("QT_SCALE_FACTOR", "1")
	directory := s.T().TempDir()
	original := color.NRGBA{R: 203, G: 45, B: 80, A: 255}
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, original)
		}
	}
	input, err := os.OpenFile(filepath.Join(directory, "original.png"), os.O_CREATE|os.O_WRONLY, 0o600)
	s.Require().NoError(err)
	s.Require().NoError(png.Encode(input, img))
	s.Require().NoError(input.Close())
	for _, name := range []string{"red", "alpha", "external", "large"} {
		s.Require().NoError(os.WriteFile(filepath.Join(directory, name+".png"), nil, 0o600))
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"icon-render-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, installErr := appearanceview.Install(engine)
	s.Require().NoError(installErr)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	output := qt.NewQVariant14(directory)
	engine.RootContext().SetContextProperty2("iconOutput", output)
	output.Delete()
	engine.LoadData([]byte(`import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true
    width: 96
    height: 96
    property string outcome: "unfinished"
    property int stage: 0
    property bool capturing: false
    function finish(value) { outcome = value; Qt.quit() }
    function capture(name, next) {
        capturing = true
        if (!icon.item.grabToImage(function(result) {
            if (!result.saveToFile(iconOutput + "/" + name + ".png")) {
                window.finish("Cannot save " + name)
                return
            }
            window.capturing = false
            window.stage = next
        }, Qt.size(icon.width, icon.height))) finish("Cannot capture " + name)
    }
    Loader {
        id: icon
        width: item ? item.size : 32
        height: width
        sourceComponent: runixIconComponent
        onLoaded: { item.source = "runix-icon:check"; item.size = 32; item.color = Qt.rgba(1, 0, 0, 1) }
    }
    Timer {
        interval: 50
        running: true
        repeat: true
        onTriggered: {
            if (!icon.item || window.capturing || icon.item.status !== Image.Ready) return
            switch (window.stage) {
            case 0: window.capture("red", 1); break
            case 1: icon.item.color = Qt.rgba(0, 1, 0, 0.5); window.stage++; break
            case 2: window.capture("alpha", 3); break
            case 3:
                icon.item.source = "file://" + iconOutput + "/original.png"
                icon.item.color = Qt.rgba(0, 0, 1, 1)
                window.stage++
                break
            case 4:
                if (icon.item.sourceWidth !== 4) { window.finish("Original source was resized"); return }
                window.capture("external", 5)
                break
            case 5:
                icon.item.source = "runix-icon:check"
                icon.item.color = Qt.rgba(1, 0, 0, 1)
                icon.item.size = 64
                window.stage++
                break
            case 6: window.capture("large", 7); break
            case 7: window.finish("ok"); break
            }
        }
    }
    Timer { interval: 5000; running: true; onTriggered: window.finish("Capture timed out") }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Require().Equal(0, qt.QApplication_Exec())
	s.Require().Equal("ok", engine.RootObjects()[0].Property("outcome").ToString())
	for _, expected := range []struct {
		name  string
		size  int
		color color.NRGBA
	}{
		{"red", 32, color.NRGBA{R: 255, A: 255}},
		{"alpha", 32, color.NRGBA{G: 255, A: 128}},
		{"external", 32, original},
		{"large", 64, color.NRGBA{R: 255, A: 255}},
	} {
		s.Run(expected.name, func() {
			file, openErr := os.Open(filepath.Join(directory, expected.name+".png"))
			s.Require().NoError(openErr)
			actual, decodeErr := png.Decode(file)
			s.Require().NoError(file.Close())
			s.Require().NoError(decodeErr)
			s.Equal(image.Rect(0, 0, expected.size, expected.size), actual.Bounds())
			var strongest color.NRGBA
			for y := range actual.Bounds().Dy() {
				for x := range actual.Bounds().Dx() {
					pixel := color.NRGBAModel.Convert(actual.At(x, y))
					value, ok := pixel.(color.NRGBA)
					s.Require().True(ok)
					if value.A > strongest.A {
						strongest = value
					}
				}
			}
			s.InDelta(expected.color.R, strongest.R, 1)
			s.InDelta(expected.color.G, strongest.G, 1)
			s.InDelta(expected.color.B, strongest.B, 1)
			s.InDelta(expected.color.A, strongest.A, 1)
		})
	}
}
