package product

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/networksettings"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/shared"
)

type proxyFormSuite struct{ suite.Suite }

func TestProxyFormSuite(t *testing.T) { suite.Run(t, new(proxyFormSuite)) }

func (s *proxyFormSuite) TestLocalErrorsFocusCorrectionAndFailedSaveRetainDraft() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	s.T().Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(root, "missing-bus"))
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	manager, err := networksettings.New(preferences.New(root))
	s.Require().NoError(err)
	defer manager.Close()
	// Fail only persistence, after the manager has loaded its valid initial policy.
	s.Require().NoError(os.MkdirAll(filepath.Join(root, "runix", "config.json"), 0o700))
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"proxy-form-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := appearanceview.Install(engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	service := notifications.New()
	defer service.Close()
	owner := installNetworkSettings(engine, manager, service)
	defer owner.delete()
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/product/NetworkSettings.qml")
	defer url.Delete()
	component.SetData(networkSettingsDocument, url)
	s.Require().True(component.IsReady(), component.ErrorString())
	engine.RootContext().SetContextProperty("proxyFormComponent", component.QObject)
	engine.LoadData([]byte(proxyFormDriver))
	s.Require().Len(engine.RootObjects(), 1)
	s.Equal(0, qt.QApplication_Exec())
	entries := service.Snapshot()
	s.Require().Len(entries, 1, "local validation must not create history entries")
	s.Equal("proxy", entries[0].Source)
}

const proxyFormDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    width: 520; height: 360; visible: true
    Loader {
        id: form
        anchors.fill: parent
        sourceComponent: proxyFormComponent
        onLoaded: item.interactionActive = true
    }
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        function field(name) {
            const pending = [form.item]
            while (pending.length) {
                const item = pending.pop()
                if (item.objectName === "network-proxy-" + name) return item.item
                pending.push(...(item.children || []))
            }
            return null
        }
        function fail(message) { console.error("Proxy validation stage " + stage + ": " + message); Qt.exit(1) }
        onTriggered: {
            if (++ticks > 150) { fail("timed out"); return }
            if (stage === 4) { form.active = true; stage++; return }
            if (!form.item || form.item.info.busy) return
            switch (stage) {
            case 0:
                if (form.item.fieldError("url")) { fail("untouched error"); return }
                field("mode").currentIndex = 2
                field("mode").activated(2)
                if (form.item.fieldError("url")) { fail("mode touched URL"); return }
                field("url").text = "invalid"
                if (!form.item.fieldError("url")) { fail("missing edited error"); return }
                form.item.dispatchAction("check")
                stage++
                break
            case 1:
                if (field("url").text !== "invalid" || !form.item.fieldError("url")) {
                    fail("snapshot replaced draft or touch state"); return
                }
                form.item.dispatchAction("save")
                stage++
                break
            case 2:
                if (!field("url").activeFocus) { fail("invalid submit focus"); return }
                field("url").text = "http://proxy.invalid:3128"
                if (form.item.fieldError("url")) { fail("correction retained error"); return }
                form.item.dispatchAction("save")
                stage++
                break
            case 3:
                if (!form.item.info.error) return
                if (field("url").text !== "http://proxy.invalid:3128") { fail("failed save lost draft"); return }
                form.active = false
                stage++
                break
            case 5:
                if (form.item.fieldError("url") || field("url").text !== "") {
                    fail("new form retained validation state"); return
                }
                Qt.quit()
            }
        }
    }
}`
