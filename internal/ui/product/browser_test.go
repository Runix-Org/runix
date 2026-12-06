package product

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/data/licenses"
	"runix/internal/desktop"
	"runix/internal/notifications"
	"runix/internal/ui/shared"
	"runix/internal/usage"
)

type browserRowSuite struct{ suite.Suite }

func TestBrowserRowSuite(t *testing.T) { suite.Run(t, new(browserRowSuite)) }

func (s *browserRowSuite) TestLicenseSourceRequiresAllowlistedHTTPURL() {
	components, err := licenses.Load()
	s.Require().NoError(err)
	s.Require().NotEmpty(components)
	owner := &browserSettings{}
	var reports []string
	report := func(message string, failure error) { reports = append(reports, message+": "+failure.Error()) }
	s.False(owner.openApprovedLicenseSource(components[0].ID, "https://example.invalid/not-listed", report))
	s.False(owner.openApprovedLicenseSource(components[0].ID, "file:///etc/passwd", report))
	s.Empty(reports, "unlisted URLs must not reach the browser or create feedback")
	s.NotEmpty(components[0].URLs)
	s.False(owner.openApprovedLicenseSource(components[0].ID, components[0].URLs[0], report),
		"an approved URL still needs the installed browser owner")
	s.Contains(strings.Join(reports, "\n"), "General Settings")
}

func (s *browserRowSuite) TestRefreshPendingFailureAndUnavailableChoice() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	ctx := s.T().Context()
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	s.T().Setenv("XDG_STATE_HOME", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	catalog := filepath.Join(root, "applications")
	s.Require().NoError(os.Mkdir(catalog, 0o700))
	entry := "[Desktop Entry]\nType=Application\nName=" + strings.Repeat("Long browser name ", 8) +
		"\nExec=/bin/true %u\nMimeType=x-scheme-handler/http;x-scheme-handler/https;\n"
	s.Require().NoError(os.WriteFile(filepath.Join(catalog, "browser.desktop"), []byte(entry), 0o600))
	snapshot, err := desktop.Discover(ctx, desktop.CatalogConfig{Roots: []string{catalog}}, 1)
	s.Require().NoError(err)
	browsers := desktop.NewBrowsers([]string{"PATH=/bin"})
	defer browsers.Close()
	browsers.Update(snapshot)
	s.Require().Len(browsers.Snapshot().Choices, 1)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"browser-row-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	appearance, err := installAppearanceTest(s.T(), engine)
	s.Require().NoError(err)
	defer appearance.Delete()
	defer engine.Delete()
	s.Require().NoError(shared.Install(engine))
	service := notifications.New()
	defer service.Close()
	durable := testPreferenceStore(s.T(), filepath.Join(root, "data"), usage.Environment{StateHome: root})
	owner := installBrowserSettings(engine, browsers, service, durable, nil)
	defer owner.stop()
	s.Require().NotNil(owner.preference)
	s.Require().NoError(owner.preference.Save(ctx, "missing.desktop"))
	db, err := sql.Open("sqlite", filepath.Join(root, "data", "runix/db.sqlite"))
	s.Require().NoError(err)
	defer db.Close()
	_, err = db.ExecContext(ctx, `CREATE TABLE browser_audit (value TEXT);
CREATE TRIGGER browser_deleted AFTER DELETE ON browser_preference
BEGIN INSERT INTO browser_audit VALUES (old.desktop_id); END;
CREATE TRIGGER browser_failure BEFORE DELETE ON browser_preference
BEGIN SELECT RAISE(FAIL, 'Private browser save failure'); END;`)
	s.Require().NoError(err)
	owner.refresh()
	owner.refresh()
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/product/BrowserSettings.qml")
	defer url.Delete()
	component.SetData(browserDocument, url)
	s.Require().True(component.IsReady(), component.ErrorString())
	engine.RootContext().SetContextProperty("browserRowComponent", component.QObject)
	engine.LoadData([]byte(browserRowDriver))
	s.Require().Len(engine.RootObjects(), 1)
	window := engine.RootObjects()[0]
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		if !window.Property("recover").ToBool() {
			return
		}
		_, recoveryErr := db.ExecContext(ctx, "DROP TRIGGER browser_failure")
		s.NoError(recoveryErr)
		value := qt.NewQVariant8(false)
		window.SetProperty("recover", value)
		value.Delete()
	})
	timer.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal("ok", window.Property("outcome").ToString())
	s.Empty(owner.preference.ID())
	var deletes int
	s.Require().NoError(db.QueryRowContext(ctx, "SELECT count(*) FROM browser_audit").Scan(&deletes))
	s.Equal(1, deletes, "initialization, refresh and duplicate activation must not write")
	s.Len(service.Snapshot(), 1, "only the real failed save creates operation feedback")
}

func (s *calculatorHelpSuite) TestExternalLinksUseCurrentCommittedBrowser() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	h, report, lookup, _ := s.fixture(false, false)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"external-link-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	defer engine.Delete()
	root := s.T().TempDir()
	store := testPreferenceStore(s.T(), root, usage.Environment{StateHome: root})
	owner := installBrowserSettings(engine, h.browsers, h.publisher, store, nil)
	defer owner.stop()
	s.Require().NotNil(owner.preference)
	s.Require().NoError(owner.preference.Save(s.T().Context(), "a.desktop"))
	engine.LoadData([]byte(`import QtQuick
Item {
    property bool next: false
    property bool accepted: false
    function open() {
        accepted = defaultBrowserState.setData(defaultBrowserState.index(0, 0),
            JSON.stringify({action: "open-url", url: "http://example.invalid/a%20b?q=x%26y#part"}), Qt.UserRole + 2)
    }
    Component.onCompleted: open()
    onNextChanged: if (next) open()
}`))
	s.Require().Len(engine.RootObjects(), 1)
	window := engine.RootObjects()[0]
	timer := qt.NewQTimer2(engine.QObject)
	attempts, stage := 0, 0
	timer.OnTimeout(func() {
		attempts++
		if attempts >= 200 || !window.Property("accepted").ToBool() {
			qt.QCoreApplication_ExitWithRetcode(1)
			return
		}
		data, err := os.ReadFile(report)
		if err != nil || owner.sourcePending {
			return
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) != stage+1 {
			return
		}
		var args []string
		s.Require().NoError(json.Unmarshal([]byte(lines[stage]), &args))
		id := "a"
		if stage == 1 {
			id = "b"
		}
		s.Equal([]string{id, "http://example.invalid/a%20b?q=x%26y#part"}, args)
		if stage == 1 {
			qt.QCoreApplication_ExitWithRetcode(0)
			return
		}
		s.Require().NoError(owner.preference.Save(s.T().Context(), "b.desktop"))
		stage++
		value := qt.NewQVariant8(true)
		window.SetProperty("next", value)
		value.Delete()
	})
	timer.Start(10)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal(1, stage)
	_, err := os.Stat(lookup)
	s.True(os.IsNotExist(err), "the committed runix choice must bypass system association lookup")
}

const browserRowDriver = `import QtQuick
import QtQuick.Controls
ApplicationWindow {
    id: window
    visible: true; width: 380; height: 300
    property string outcome: "pending"
    property bool recover: false
    property int stage: 0
    Loader { id: browser; anchors.fill: parent; sourceComponent: browserRowComponent }
    function require(condition, message) {
        if (condition) return true
        outcome = message
        Qt.quit()
        return false
    }
    Timer {
        interval: 25; running: true; repeat: true
        onTriggered: {
            const page = browser.item
            if (!page || !page.browserBox || !page.browserBox.item) return
            const box = page.browserBox.item
            switch (window.stage) {
            case 0:
                if (!window.require(page.browserInfo.id === "missing.desktop"
                        && box.displayText.indexOf("Unavailable") >= 0,
                        "initial refresh replaced the unavailable saved identity")) return
                box.activated(0)
                if (!window.require(page.browserInfo.busy && !box.enabled
                        && page.browserInfo.id === "missing.desktop"
                        && box.displayText.indexOf("Unavailable") >= 0,
                        "pending save exposed an uncommitted value or left the control enabled")) return
                box.activated(0)
                window.stage++
                break
            case 1:
                if (page.browserInfo.busy) return
                if (!window.require(page.browserInfo.error.length > 0 && box.enabled
                        && page.browserInfo.id === "missing.desktop"
                        && box.displayText.indexOf("Unavailable") >= 0,
                        "failed write changed the previous choice")) return
                window.recover = true
                window.stage++
                break
            case 2:
                if (window.recover) return
                box.activated(0)
                window.stage++
                break
            case 3:
                if (page.browserInfo.busy) return
                if (!window.require(page.browserInfo.id === "" && box.displayText === "System default"
                        && page.browserInfo.error === "", "confirmed retry did not publish the saved value")) return
                box.activated(0)
                window.outcome = "ok"
                Qt.quit()
            }
        }
    }
    Timer { interval: 4000; running: true; onTriggered: { window.outcome = "timeout"; Qt.quit() } }
}`
