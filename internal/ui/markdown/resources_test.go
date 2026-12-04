package markdown

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
)

type ResourceSuite struct{ suite.Suite }

func TestResourceSuite(t *testing.T) { suite.Run(t, new(ResourceSuite)) }

func (s *ResourceSuite) TestScopedPreloadedImageDeliveryAndAdmission() {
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
	s.Require().NoError(installResources(engine))
	image := qt.NewQImage3(4, 3, qt.QImage__Format_ARGB32)
	defer image.Delete()
	image.Fill(0xffc04080)
	const uri = "attachment://11111111-1111-4111-8111-111111111111"
	s.Require().NoError(RegisterAttachment(engine, "owner-a", uri, image))
	preview := func(owner, destination string) string {
		data, err := json.Marshal(map[string]any{"text": "![image](" + destination + ")", "owner": owner, "width": 100})
		s.Require().NoError(err)
		return renderPreview(string(data), engine)
	}
	html := preview("owner-a", uri)
	s.Require().Contains(html, `<img src="image://runix-markdown/`)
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
}
