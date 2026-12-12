package notesview

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/markdown"
	"runix/internal/notes"
	markdownview "runix/internal/ui/markdown"
)

type imageWorkflowSuite struct{ suite.Suite }

func TestImageWorkflowSuite(t *testing.T) { suite.Run(t, new(imageWorkflowSuite)) }

func (s *imageWorkflowSuite) TestUTF16InsertionBoundaries() {
	source := "a😀я"
	for _, tc := range []struct {
		position, offset int
		valid            bool
	}{
		{0, 0, true}, {1, 1, true}, {2, 0, false}, {3, 5, true}, {4, 7, true}, {-1, 0, false}, {5, 7, false},
	} {
		offset, valid := sourceBoundary(source, tc.position)
		s.Equal(tc.valid, valid)
		if valid {
			s.Equal(tc.offset, offset)
		}
	}
}

func (s *imageWorkflowSuite) pump(done func() bool) {
	s.T().Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !done() && time.Now().Before(deadline) {
		qt.QCoreApplication_ProcessEvents()
		time.Sleep(time.Millisecond)
	}
	s.Require().True(done(), "image operation did not settle")
}

func (s *imageWorkflowSuite) TestPartialInsertionOriginalBytesAndStaleSession() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"notes-image-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	s.Require().NoError(markdownview.Install(engine))
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	store, err := notes.Open(ctx, data, nil)
	s.Require().NoError(err)
	a, err := Install(engine, store, nil, nil, nil, nil, nil)
	s.Require().NoError(err)
	defer func() {
		s.NoError(store.Editors().Shutdown(ctx))
		a.shutdownOK.Store(true)
		a.Stop()
		engine.Delete()
		a.Delete()
		s.NoError(data.Close(ctx))
	}()
	session, err := store.Editors().Open(ctx, "")
	s.Require().NoError(err)
	a.current = session
	a.sessions[session] = struct{}{}
	a.state.ID = session.Snapshot().Note.ID
	s.Require().NoError(session.EditTitle("Images"))
	s.Require().NoError(session.Edit("before 😀 after"))
	a.state.Source = session.Snapshot().Content
	target, err := a.imageTarget(command{ID: a.state.ID, Start: 7, End: 9})
	s.Require().NoError(err)
	var encoded bytes.Buffer
	bitmap := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	bitmap.SetNRGBA(1, 1, color.NRGBA{R: 120, G: 40, B: 200, A: 80})
	s.Require().NoError(png.Encode(&encoded, bitmap))
	directory := s.T().TempDir()
	valid := filepath.Join(directory, "original.wrong-extension")
	invalid := filepath.Join(directory, "broken.png")
	s.Require().NoError(os.WriteFile(valid, encoded.Bytes(), 0o600))
	s.Require().NoError(os.WriteFile(invalid, []byte("not an image"), 0o600))
	a.prepareImages(target, clipboardImage{files: []string{invalid, valid}})
	s.pump(func() bool { return !a.state.ImageBusy })
	s.Contains(a.state.ImageError, "1 image inputs were not added")
	source := session.Snapshot().Content
	s.True(strings.HasPrefix(source, "before ![Image](attachment://"))
	s.True(strings.HasSuffix(source, "\n after"))
	doc := markdown.Analyze(source)
	s.Require().Len(doc.Images, 1)
	id := strings.TrimPrefix(doc.Images[0].Destination, "attachment://")
	payload, release, err := session.ReadMedia(ctx, id)
	s.Require().NoError(err)
	s.Equal(encoded.Bytes(), payload)
	release()
	s.Require().NoError(session.Flush(ctx))
	original, err := store.Get(ctx, a.state.ID)
	s.Require().NoError(err)
	duplicate, err := store.Duplicate(ctx, original.ID, original.Revision)
	s.Require().NoError(err)
	copyDoc := markdown.Analyze(duplicate.Content)
	s.Require().Len(copyDoc.Images, 1)
	copyID := strings.TrimPrefix(copyDoc.Images[0].Destination, "attachment://")
	s.NotEqual(id, copyID)
	payload, release, err = store.ReadMedia(ctx, duplicate.ID, copyID)
	s.Require().NoError(err)
	s.Equal(encoded.Bytes(), payload)
	release()
	_, _, err = store.ReadMedia(ctx, duplicate.ID, id)
	s.Error(err)

	// A later edit must defeat an already prepared insertion, even before delivery.
	target, err = a.imageTarget(command{ID: a.state.ID, Start: 0, End: 0})
	s.Require().NoError(err)
	a.prepareImages(target, clipboardImage{files: []string{valid}})
	s.Require().NoError(session.Edit("new typing wins"))
	s.pump(func() bool { return !a.state.ImageBusy })
	s.Equal("new typing wins", session.Snapshot().Content)
	s.Contains(a.state.ImageError, "note changed")

	// Ordinary file-list paste stays text; explicit image paste admits local files.
	mime := qt.NewQMimeData()
	runtime.SetFinalizer(mime, nil)
	mime.SetData("text/uri-list", []byte("file://"+valid+"\r\n"))
	qt.QGuiApplication_Clipboard().SetMimeData(mime)
	_, handled, err := readClipboardImage(false)
	s.NoError(err)
	s.False(handled)
	input, handled, err := readClipboardImage(true)
	s.NoError(err)
	s.True(handled)
	s.Equal([]string{valid}, input.files)
	mime = qt.NewQMimeData()
	runtime.SetFinalizer(mime, nil)
	mime.SetData("image/png", encoded.Bytes())
	qt.QGuiApplication_Clipboard().SetMimeData(mime)
	input, handled, err = readClipboardImage(false)
	s.NoError(err)
	s.True(handled)
	s.Equal(encoded.Bytes(), input.encoded)
	nativeBitmap := qt.NewQImage3(3, 2, qt.QImage__Format_ARGB32)
	runtime.SetFinalizer(nativeBitmap, nil)
	defer nativeBitmap.Delete()
	nativeBitmap.Fill(0x80402010)
	qt.QGuiApplication_Clipboard().SetImage(nativeBitmap)
	input, handled, err = readClipboardImage(false)
	s.Require().NoError(err)
	s.Require().True(handled)
	s.Require().NotNil(input.bitmap)
	target, err = a.imageTarget(command{ID: a.state.ID, Start: 0, End: 0})
	s.Require().NoError(err)
	a.prepareImages(target, input)
	s.pump(func() bool { return !a.state.ImageBusy })
	s.Empty(a.state.ImageError)
	s.Contains(session.Snapshot().Content, "![Image](attachment://")
	s.Require().NoError(session.Flush(ctx))

	beforeSwitch := session.Snapshot().Content
	target, err = a.imageTarget(command{ID: a.state.ID, Start: 0, End: 0})
	s.Require().NoError(err)
	a.prepareImages(target, clipboardImage{files: []string{valid}})
	a.cancelImagePreparation()
	replacement, err := store.Editors().Open(ctx, "")
	s.Require().NoError(err)
	defer func() { s.NoError(replacement.Close(ctx, true)) }()
	s.Require().NoError(replacement.Edit("replacement stays untouched"))
	a.current = replacement
	a.sessions[replacement] = struct{}{}
	a.state.ID = replacement.Snapshot().Note.ID
	a.state.Source = replacement.Snapshot().Content
	s.pump(func() bool { return !a.state.ImageBusy })
	s.Equal(beforeSwitch, session.Snapshot().Content)
	s.Equal("replacement stays untouched", replacement.Snapshot().Content)

	mime = qt.NewQMimeData()
	runtime.SetFinalizer(mime, nil)
	mime.SetData("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	mime.SetText("do not silently paste this instead")
	qt.QGuiApplication_Clipboard().SetMimeData(mime)
	_, handled, err = readClipboardImage(false)
	s.True(handled)
	s.ErrorContains(err, "static PNG or JPEG")
}
