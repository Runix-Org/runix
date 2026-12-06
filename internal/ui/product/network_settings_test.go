package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/networksettings"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/secretstorage"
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
	data, err := datadb.Open(s.T().Context(), datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	values := &proxyPreferenceFixture{Database: preferences.NewDatabase(data)}
	secrets, err := secretstorage.New(values)
	s.Require().NoError(err)
	defer secrets.Close()
	manager, err := networksettings.New(values, secrets)
	s.Require().NoError(err)
	values.fail.Store(true)
	defer manager.Close()
	reachable := httptest.NewServer(http.NotFoundHandler())
	defer reachable.Close()
	replacement := httptest.NewServer(http.NotFoundHandler())
	defer replacement.Close()
	unavailable, err := (&net.ListenConfig{}).Listen(s.T().Context(), "tcp", "127.0.0.1:0")
	s.Require().NoError(err)
	unavailableURL := "http://" + unavailable.Addr().String()
	s.Require().NoError(unavailable.Close())
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"proxy-form-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := installAppearanceTest(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	service := notifications.New()
	defer service.Close()
	owner := installNetworkSettings(engine, manager, secrets, service)
	defer owner.delete()
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/product/NetworkSettings.qml")
	defer url.Delete()
	component.SetData(networkSettingsDocument, url)
	s.Require().True(component.IsReady(), component.ErrorString())
	engine.RootContext().SetContextProperty("proxyFormComponent", component.QObject)
	engine.LoadData([]byte(fmt.Sprintf(proxyFormDriver, reachable.URL, replacement.URL, unavailableURL)))
	s.Require().Len(engine.RootObjects(), 1)
	recovery := qt.NewQTimer2(engine.QObject)
	recovery.OnTimeout(func() {
		if owner.state.Error != "" {
			values.fail.Store(false)
			recovery.Stop()
		}
	})
	recovery.Start(10)
	s.Equal(0, qt.QApplication_Exec(), engine.RootObjects()[0].Property("failure").ToString())
	entries := service.Snapshot()
	s.Require().Len(entries, 1, "local validation must not create history entries")
	s.Equal("proxy", entries[0].Source)
}

type proxyPreferenceFixture struct {
	*preferences.Database
	fail atomic.Bool
}

func (s *proxyPreferenceFixture) Update(change func(map[string]json.RawMessage) error) error {
	if s.fail.Load() {
		return errors.New("private preference save failed")
	}
	return s.Database.Update(change)
}

const proxyFormDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    width: 520; height: 360; visible: true
    property string failure: ""
    readonly property string reachableURL: %q
    readonly property string replacementURL: %q
    readonly property string unavailableURL: %q
    Loader {
        id: form
        anchors.fill: parent
        sourceComponent: proxyFormComponent
        onLoaded: {
            item.interactionActive = true
        }
    }
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        function field(name) {
            const pending = [form.item]
            while (pending.length) {
                const item = pending.pop()
                if (item.objectName === "network-proxy-" + name) return item.item || item
                pending.push(...(item.children || []))
            }
            return null
        }
        function choose(index) {
            field("mode").currentIndex = index
            field("mode").activated(index)
        }
        function endpoint(url) {
            const address = url.substring(url.indexOf("://") + 3).split(":")
            field("host").text = address[0]
            field("port").text = address[1]
        }
        function errorRevealed(name) {
            const control = field(name), helper = field(name + "-error"), view = form.item.contentItem
            return control.mapToItem(view, 0, 0).y >= 0
                && helper.mapToItem(view, 0, helper.height).y <= view.height
        }
        function fail(message) { failure = "Proxy form stage " + stage + ": " + message; Qt.exit(1) }
        onTriggered: {
            if (++ticks > 300) { fail("timed out"); return }
            if (stage === 6) { form.active = true; stage++; return }
            if (!form.item || form.item.info.busy) return
            switch (stage) {
            case 0:
                if (field("configure").enabled) { fail("environment mode enabled Configure"); return }
                choose(2)
                if (!form.item.editorOpen || form.item.info.config.mode !== "system") {
                    fail("first custom selection changed policy"); return
                }
                form.item.discardDraft()
                if (form.item.editorOpen || form.item.info.config.mode !== "system") {
                    fail("discard changed the saved mode"); return
                }
                form.item.openEditor(true)
                if (field("authentication").checked || field("username").visible || field("password").visible) {
                    fail("new profile exposed authentication fields"); return
                }
                for (const [index, port] of [[0, "80"], [1, "443"], [2, "1080"], [3, "1080"]]) {
                    field("protocol").currentIndex = index
                    field("protocol").activated(index)
                    if (field("port").placeholderText !== port) { fail("wrong default port"); return }
                }
                field("protocol").currentIndex = 0
                field("protocol").activated(0)
                field("host").text = "invalid/path"
                field("port").text = "0"
                form.item.send({action: "check", revision: form.item.info.revision})
                stage++
                break
            case 1:
                if (field("host").text !== "invalid/path" || !form.item.fieldError("host")) {
                    fail("probe replaced draft or edited error"); return
                }
                if (!form.item.dirty) {
                    fail("draft became clean after a validation snapshot"); return
                }
                form.item.dispatchAction("save")
                stage++
                break
            case 2:
                if (!field("host").activeFocus) { fail("first invalid focus"); return }
                if (!errorRevealed("host")) { fail("focused host error is outside viewport"); return }
                endpoint(reachableURL)
                field("port").text = "65536"
                form.item.dispatchAction("save")
                stage++
                break
            case 3:
                if (!field("port").activeFocus || !form.item.fieldError("port")) {
                    fail("port error focus"); return
                }
                if (!errorRevealed("port")) { fail("focused port error is outside viewport"); return }
                endpoint(reachableURL)
                form.item.dispatchAction("test-connection")
                stage = 30
                break
            case 30:
                if (!form.item.info.test_result) return
                if (form.item.info.saved || form.item.info.config.mode !== "system" || !form.item.editorOpen) {
                    fail("connection test saved or activated draft"); return
                }
                field("authentication").checked = true
                field("authentication").toggled()
                if (form.item.info.test_result) { fail("draft edit retained old test result"); return }
                if (!field("username").visible || !field("password").visible) {
                    fail("authentication fields stayed hidden"); return
                }
                form.item.dispatchAction("save")
                stage = 31
                break
            case 31:
                if (!field("username").activeFocus || !form.item.fieldError("username")) {
                    fail("authentication accepted an empty username"); return
                }
                field("username").text = "private-user"
                form.item.dispatchAction("save")
                stage = 32
                break
            case 32:
                if (!field("password").activeFocus || !form.item.fieldError("password")) {
                    fail("authentication accepted an empty password"); return
                }
                field("authentication").checked = false
                field("authentication").toggled()
                if (field("username").visible || field("password").visible) {
                    fail("disabled authentication exposed credentials"); return
                }
                form.item.dispatchAction("save")
                stage = 4
                break
            case 4:
                if (!form.item.info.error) return
                if (!form.item.editorOpen || field("host").text !== "127.0.0.1"
                    || form.item.info.config.mode !== "system") {
                    fail("failed persistence lost draft or changed policy"); return
                }
                form.active = false
                stage = 6
                break
            case 7:
                if (form.item.editorOpen || form.item.dirty) { fail("recreated stale editor"); return }
                form.item.openEditor(true)
                endpoint(reachableURL)
                form.item.dispatchAction("save")
                stage++
                break
            case 8:
                if (form.item.info.saved !== 1) return
                if (form.item.editorOpen || form.item.info.config.mode !== "custom"
                    || form.item.info.config.url !== reachableURL) {
                    fail("profile save did not activate and close"); return
                }
                if (!field("configure").enabled) { fail("custom mode disabled Configure"); return }
                choose(1)
                stage++
                break
            case 9:
                if (form.item.info.config.mode !== "direct") return
                if (form.item.info.config.url !== reachableURL) { fail("mode switch deleted profile"); return }
                if (field("configure").enabled) { fail("direct mode enabled Configure"); return }
                form.item.openEditor(false)
                endpoint(replacementURL)
                form.item.dispatchAction("save")
                stage++
                break
            case 10:
                if (form.item.info.saved !== 2) return
                if (form.item.editorOpen || form.item.info.config.mode !== "direct"
                    || form.item.info.config.url !== replacementURL) {
                    fail("inactive edit activated proxy or lost profile"); return
                }
                form.item.openEditor(false)
                endpoint(unavailableURL)
                form.item.dispatchAction("save")
                stage++
                break
            case 11:
                if (!form.item.fieldError("host")) return
                if (!form.item.editorOpen || !field("host").activeFocus
                    || form.item.info.config.url !== replacementURL || form.item.info.saved !== 2
                    || form.item.info.config.mode !== "direct") {
                    fail("failed connection changed policy or lost draft focus"); return
                }
                endpoint(reachableURL)
                form.item.dispatchAction("save")
                stage++
                break
            case 12:
                if (form.item.info.saved !== 3) return
                choose(2)
                stage++
                break
            case 13:
                if (form.item.info.config.mode !== "custom") return
                if (form.item.info.error || form.item.editorOpen
                    || form.item.info.config.url !== reachableURL) {
                    fail("retained activation did not recover"); return
                }
                Qt.quit()
            }
        }
    }
}`
