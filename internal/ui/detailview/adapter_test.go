package detailview

import (
	"runtime"
	"testing"

	"runix/internal/ui/shared"
	"runix/internal/uitest"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
)

type AdapterSuite struct{ suite.Suite }

func TestAdapterSuite(t *testing.T) { suite.Run(t, new(AdapterSuite)) }

func (s *AdapterSuite) TestClearingSelectedResultRemovesOldDetail() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"detail-regression", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	appearance, appearanceErr := uitest.InstallAppearance(s.T(), engine)
	s.Require().NoError(appearanceErr)
	defer appearance.Delete()
	seen := false
	adapter, err := Install(engine, func(id string) (string, string) {
		seen = id == "selected-record"
		return "plain", "Old selected content"
	}, nil)
	s.Require().NoError(err)
	defer func() {
		engine.Delete()
		adapter.Delete()
	}()
	s.Require().NoError(shared.Install(engine))
	engine.LoadData([]byte(`import QtQuick
Item {
    width: 500
    height: 300
    Repeater {
        model: detailState
        delegate: Loader {
            width: 500
            height: 300
            sourceComponent: detailPanelComponent
            onLoaded: {
                item.state = model
                item.contentID = "selected-record"
                item.contentID = ""
                model.command = JSON.stringify({op: "copy", text: "raw/path  α\nsecond\tline"})
            }
        }
    }
}`))
	s.Require().Len(engine.RootObjects(), 1)
	s.Require().True(seen, "The fixture must first display selected content")
	s.Empty(adapter.info.ID)
	s.Equal("plain", adapter.info.Format)
	s.NotContains(adapter.info.HTML, "Old selected content")
	s.Equal("raw/path  α\nsecond\tline", qt.QGuiApplication_Clipboard().Text())
	s.Equal("Value copied.", adapter.info.CopyStatus)
}
