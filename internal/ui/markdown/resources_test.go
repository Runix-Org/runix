package markdown

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/ui/imageio"
)

type ResourceSuite struct{ suite.Suite }

func TestResourceSuite(t *testing.T) { suite.Run(t, new(ResourceSuite)) }

func (s *ResourceSuite) TestScopedAndAsyncImageDeliveryAndAdmission() {
	if os.Getenv("RUNIX_MARKDOWN_RESOURCE_TEST") != "1" {
		executable, err := os.Executable()
		s.Require().NoError(err)
		ctx, cancel := context.WithTimeout(s.T().Context(), 15*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, executable, "-test.run=^TestResourceSuite$", "-test.timeout=10s")
		command.Env = append(os.Environ(), "RUNIX_MARKDOWN_RESOURCE_TEST=1")
		output, err := command.CombinedOutput()
		s.Require().NoError(err, "%s", output)
		return
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"markdown-resource-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	defer engine.Delete()
	defer StopAttachmentResolver(engine)
	s.Require().NoError(Install(engine))

	image := qt.NewQImage3(4, 3, qt.QImage__Format_ARGB32)
	defer image.Delete()
	image.Fill(0xffc04080)
	const uri = "attachment://11111111-1111-4111-8111-111111111111"
	s.Require().NoError(RegisterAttachment(engine, "owner-a", uri, image))
	preview := func(owner, destination string) string {
		data, err := json.Marshal(map[string]any{
			"text": "![image](" + destination + ")", "owner": owner, "width": 100,
		})
		s.Require().NoError(err)
		return renderPreview(string(data), engine)
	}
	html := preview("owner-a", uri)
	s.Contains(html, `<img src="image://runix-markdown/`)
	s.NotContains(preview("owner-b", uri), "<img")
	s.NotContains(preview("owner-a", "file:///private.png"), "<img")
	_, tail, found := strings.Cut(html, `src="`)
	s.Require().True(found)
	source, _, found := strings.Cut(tail, `"`)
	s.Require().True(found)
	value := qt.NewQVariant14(source)
	engine.RootContext().SetContextProperty2("previewImage", value)
	value.Delete()
	engine.LoadData([]byte(`import QtQuick
Image {
    source: previewImage
    property bool loaded: status === Image.Ready
    property int actualWidth: sourceSize.width
    property int actualHeight: sourceSize.height
}`))
	s.Require().Len(engine.RootObjects(), 1)
	root := engine.RootObjects()[0]
	deadline := time.Now().Add(time.Second)
	for !root.Property("loaded").ToBool() && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.True(root.Property("loaded").ToBool(), "Qt must load the actual memory-only image provider URL")
	s.Equal(4, root.Property("actualWidth").ToInt())
	s.Equal(3, root.Property("actualHeight").ToInt())
	for index := 1; index < 256; index++ {
		destination := fmt.Sprintf("attachment://%08x-1111-4111-8111-111111111111", index)
		s.Require().NoError(RegisterAttachment(engine, "owner-a", destination, image))
	}
	s.ErrorContains(RegisterAttachment(
		engine, "owner-a", "attachment://ffffffff-1111-4111-8111-111111111111", image,
	), "full")
	s.Contains(preview("owner-a", uri), "<img", "rejected admission must preserve an existing resource")
	ClearAttachments(engine, "owner-b")
	s.Contains(preview("owner-a", uri), "<img")
	ClearAttachments(engine, "owner-a")
	s.NotContains(preview("owner-a", uri), "<img")

	const asyncURI = "attachment://22222222-2222-4222-8222-222222222222"
	const staleURI = "attachment://33333333-3333-4333-8333-333333333333"
	const hiddenURI = "attachment://55555555-5555-4555-8555-555555555555"
	const saturationA = "attachment://66666666-6666-4666-8666-666666666666"
	const saturationB = "attachment://77777777-7777-4777-8777-777777777777"
	const wakeURI = "attachment://88888888-8888-4888-8888-888888888888"
	encoded, err := imageio.EncodeBitmap(context.Background(), image)
	s.Require().NoError(err)
	var resolverCalls, releaseCalls atomic.Int32
	staleStarted := make(chan string, 4)
	s.Require().NoError(SetAttachmentResolver(engine, func(
		ctx context.Context, owner, relation string,
	) ([]byte, func(), error) {
		resolverCalls.Add(1)
		release := func() { releaseCalls.Add(1) }
		if owner != "owner-async" {
			return nil, release, errors.New("owner mismatch")
		}
		if relation == staleURI || relation == hiddenURI || relation == saturationA || relation == saturationB {
			staleStarted <- relation
			<-ctx.Done()
		}
		if relation != asyncURI && relation != staleURI && relation != hiddenURI &&
			relation != saturationA && relation != saturationB && relation != wakeURI {
			return nil, release, errors.New("relation mismatch")
		}
		return encoded, release, nil
	}))
	manager := managerFor(engine)
	request := func(view, owner, text string, visible bool) string {
		raw, marshalErr := json.Marshal(map[string]any{
			"text": text, "owner": owner, "view": view, "visible": visible, "width": 100,
		})
		s.Require().NoError(marshalErr)
		return renderPreview(string(raw), engine)
	}
	waitForReservations := func() {
		reservationDeadline := time.Now().Add(time.Second)
		for manager.reservedBytes != 0 && time.Now().Before(reservationDeadline) {
			qt.QCoreApplication_ProcessEvents()
			time.Sleep(time.Millisecond)
		}
		s.Equal(int64(0), manager.reservedBytes, "completed requests release their cache reservations")
	}
	markdownText := "![authorized](" + asyncURI + ")\n" +
		"![file](file:///private/image.png) ![remote](https://example.invalid/x.png) " +
		"![data](data:image/png;base64,AAAA) ![qrc](qrc:/private.png)\n" +
		"`![code](" + asyncURI + ")`\n\n    ![indented code](" + asyncURI + ")\n" +
		"<img src=\"file:///private/raw.png\">"
	html = request("authorized-view", "owner-async", markdownText, true)
	s.NotContains(html, "image://runix-markdown/")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		html = request("authorized-view", "owner-async", markdownText, true)
		if strings.Contains(html, "image://runix-markdown/") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	s.Contains(html, "image://runix-markdown/")
	s.Equal(int32(1), resolverCalls.Load(), "only the real attachment image may be resolved")
	s.Equal(int32(1), releaseCalls.Load(), "the resolver read hold must always be released")
	s.LessOrEqual(manager.loadedBytes, int64(64<<20), "registered preview pixels stay within the shared cache budget")
	_, sourceTail, found := strings.Cut(html, `src="`)
	s.Require().True(found)
	imageSource, _, found := strings.Cut(sourceTail, `"`)
	s.Require().True(found)
	imageSourceValue := qt.NewQVariant14(imageSource)
	engine.RootContext().SetContextProperty2("previewImage", imageSourceValue)
	imageSourceValue.Delete()
	engine.LoadData([]byte(`import QtQuick
Image {
    source: previewImage
    property bool loaded: status === Image.Ready
    property int actualWidth: sourceSize.width
    property int actualHeight: sourceSize.height
}`))
	roots := engine.RootObjects()
	s.Require().NotEmpty(roots)
	root = roots[len(roots)-1]
	deadline = time.Now().Add(time.Second)
	for !root.Property("loaded").ToBool() && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.True(root.Property("loaded").ToBool(), "Qt must load the asynchronously resolved image")
	s.Equal(4, root.Property("actualWidth").ToInt())
	s.Equal(3, root.Property("actualHeight").ToInt())

	foreignHTML := request("foreign-view", "owner-foreign", "![foreign]("+asyncURI+")", true)
	s.NotContains(foreignHTML, "image://runix-markdown/")
	deadline = time.Now().Add(time.Second)
	for resolverCalls.Load() < 2 && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.Equal(int32(2), resolverCalls.Load())
	s.Equal(int32(2), releaseCalls.Load(), "foreign-owner reads must also release their hold")
	waitForReservations()
	unsafeHTML := request("unsafe-view", "owner-async",
		"![file](file:///tmp/x.png) ![remote](https://example.invalid/x.png) ![data](data:image/png;base64,AA==)", true)
	s.NotContains(unsafeHTML, "image://runix-markdown/")
	s.Equal(int32(2), resolverCalls.Load(), "unsafe destinations must never reach the resolver")

	staleHTML := request("stale-view", "owner-async", "![stale]("+staleURI+")", true)
	s.NotContains(staleHTML, "image://runix-markdown/")
	select {
	case relation := <-staleStarted:
		s.Equal(staleURI, relation)
	case <-time.After(time.Second):
		s.FailNow("stale resolver did not start")
	}
	currentHTML := request("stale-view", "owner-async", "current source", true)
	s.NotContains(currentHTML, "image://runix-markdown/")
	deadline = time.Now().Add(time.Second)
	for releaseCalls.Load() < 3 && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.Equal(int32(3), releaseCalls.Load(), "stale resolver read hold must be released")
	waitForReservations()
	qt.QCoreApplication_ProcessEvents()
	s.NotContains(request("stale-view", "owner-async", "current source", true), "image://runix-markdown/")

	hiddenHTML := request("hidden-view", "owner-async", "![hidden]("+hiddenURI+")", true)
	s.NotContains(hiddenHTML, "image://runix-markdown/")
	select {
	case relation := <-staleStarted:
		s.Equal(hiddenURI, relation)
	case <-time.After(time.Second):
		s.FailNow("hidden-view resolver did not start")
	}
	s.NotContains(request("hidden-view", "owner-async", "![hidden]("+hiddenURI+")", false),
		"image://runix-markdown/")
	deadline = time.Now().Add(time.Second)
	for releaseCalls.Load() < 4 && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.Equal(int32(4), releaseCalls.Load(), "hidden resolver read hold must be released")
	waitForReservations()
	s.LessOrEqual(manager.loadedBytes, int64(64<<20))
	request("authorized-view", "owner-async", markdownText, false)
	request("unsafe-view", "owner-async", "", false)
	s.Greater(registeredResourceBytes(engine), int64(0), "another visible owner view preserves provider images")
	request("stale-view", "owner-async", "", false)
	s.Equal(int64(0), registeredResourceBytes(engine), "leaving the last owner view clears provider storage")
	s.Equal(int64(0), manager.loadedBytes, "leaving the last owner view clears its decoded cache")
	readmission := request("readmission-view", "owner-async", "![authorized]("+asyncURI+")", true)
	deadline = time.Now().Add(2 * time.Second)
	for !strings.Contains(readmission, "image://runix-markdown/") && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		readmission = request("readmission-view", "owner-async", "![authorized]("+asyncURI+")", true)
		time.Sleep(time.Millisecond)
	}
	s.Contains(readmission, "image://runix-markdown/", "a cleared owner can load its attachment again")
	s.Equal(int32(5), releaseCalls.Load(), "readmission releases its authorized read hold")
	request("readmission-view", "owner-async", "", false)
	oldNotify := manager.notify
	var notifications atomic.Int32
	manager.notify = func() {
		notifications.Add(1)
		oldNotify()
	}
	request("saturation-a-view", "owner-async", "![blocked]("+saturationA+")", true)
	request("saturation-b-view", "owner-async", "![blocked]("+saturationB+")", true)
	started := map[string]bool{}
	for range 2 {
		select {
		case relation := <-staleStarted:
			started[relation] = true
		case <-time.After(time.Second):
			s.FailNow("both preview slots must become occupied")
		}
	}
	s.True(started[saturationA] && started[saturationB])
	const wakeText = "![wake](" + wakeURI + ")"
	wakeHTML := request("replacement-view", "owner-async", wakeText, true)
	s.NotContains(wakeHTML, "image://runix-markdown/", "both reservations should defer the replacement view")
	callsBeforeWake := resolverCalls.Load()
	notificationsBeforeWake := notifications.Load()
	request("saturation-a-view", "owner-async", "", false)
	deadline = time.Now().Add(time.Second)
	for (releaseCalls.Load() < 6 || notifications.Load() <= notificationsBeforeWake) && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.Equal(int32(6), releaseCalls.Load(), "cancellation releases the stale request hold")
	s.Greater(notifications.Load(), notificationsBeforeWake,
		"draining the stale result notifies views after releasing its reservation")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		wakeHTML = request("replacement-view", "owner-async", wakeText, true)
		if strings.Contains(wakeHTML, "image://runix-markdown/") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	s.Contains(wakeHTML, "image://runix-markdown/", "replacement view uses the released slot")
	s.Greater(resolverCalls.Load(), callsBeforeWake, "replacement relation reaches the resolver after wakeup")
}

func (s *ResourceSuite) TestEngineDestructionCleansAttachmentManager() {
	if os.Getenv("RUNIX_MARKDOWN_RESOURCE_TEST") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"markdown-engine-lifecycle-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	s.Require().NoError(Install(engine))
	s.Require().NoError(SetAttachmentResolver(engine, func(
		context.Context, string, string,
	) ([]byte, func(), error) {
		return nil, nil, errors.New("unexpected read")
	}))
	key := engineKey(engine)
	manager := managerFor(engine)
	s.NotNil(manager)
	engine.Delete()
	_, exists := attachmentManagers.Load(key)
	s.False(exists, "destroying a shared engine removes its attachment manager")
	s.True(manager.stopped, "destroying the engine joins resolver workers")
	s.Nil(manager.engine, "the fallback does not retain a dead engine pointer")
}
