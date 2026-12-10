package icons

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	icondata "runix/data/icons"

	qt "github.com/mappu/miqt/qt6"

	"github.com/stretchr/testify/suite"
)

type SourceSuite struct{ suite.Suite }

func TestSourceSuite(t *testing.T) { suite.Run(t, new(SourceSuite)) }

func (s *SourceSuite) TestEmbeddedIconNotices() {
	notices := icondata.Notices()
	s.Contains(notices["LICENSE"], "ISC License")
	s.Contains(notices["LICENSE"], "Cole Bemis 2013-2022")
	s.Contains(notices["FEATHER-LICENSE"], "The MIT License (MIT)")
	s.Contains(notices["UPSTREAM"], "f12b0de177fbc2a6795e99be065887e72b237123")
}

func (s *SourceSuite) TestCacheEvictionNegativeEntriesAndExplicitRefresh() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"icon-test", "-platform", "offscreen"})
	defer app.Delete()
	source := New(nil, nil)
	directory := s.T().TempDir()
	path := filepath.Join(directory, "icon.png")
	s.Require().NoError(os.WriteFile(path, []byte("corrupt"), 0o600))
	fallback := source.URL("", path)
	fallbackPNG, fallbackErr := base64.StdEncoding.DecodeString(strings.TrimPrefix(fallback, "data:image/png;base64,"))
	s.Require().NoError(fallbackErr)
	fallbackRaster, fallbackErr := png.Decode(bytes.NewReader(fallbackPNG))
	s.Require().NoError(fallbackErr)
	corner, cornerOK := color.NRGBAModel.Convert(fallbackRaster.At(0, 0)).(color.NRGBA)
	s.Require().True(cornerOK)
	stroke, strokeOK := color.NRGBAModel.Convert(fallbackRaster.At(12, 64)).(color.NRGBA)
	s.Require().True(strokeOK)
	s.Zero(corner.A, "window artwork leaves the background transparent")
	s.Equal(uint8(0x8b), stroke.R, "fallback uses the neutral Lucide stroke")
	s.Greater(stroke.A, uint8(0), "fallback contains the app-window outline")
	owned := source.URL("runix-settings", "")
	shortcut := source.URL("runix-shortcut", "")
	s.Equal("runix-icon:link", shortcut)
	s.Equal("runix-icon:settings", owned)
	s.Equal("runix-icon:app-window", source.URL("runix-applications", ""))
	s.Equal("runix-icon:keyboard", source.URL("runix-commands", ""))
	s.Equal("runix-icon:runix", source.URL("runix-search", ""))
	for _, icon := range []string{"folder", "link", "globe", "file-text", "inbox"} {
		s.Equal("runix-icon:"+icon, source.URL("runix-shortcut-group-"+icon, ""))
	}
	s.Equal(source.URL("runix-shortcut", ""), shortcut, "owned icon URL remains stable")
	s.Equal(source.URL("", ""), fallback)
	s.Equal(source.URL("invalid/name", ""), fallback)
	s.Equal(source.URL("theme-name", path), fallback)
	s.Equal(source.URL("", "relative.png"), fallback)
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	var data bytes.Buffer
	s.Require().NoError(png.Encode(&data, img))
	s.Require().NoError(os.WriteFile(path, data.Bytes(), 0o600))
	s.Equal(fallback, source.URL("", path), "negative lookup stays cached until refresh")
	source.Refresh(false)
	loaded := source.URL("", path)
	s.NotEqual(fallback, loaded)
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(loaded, "data:image/png;base64,"))
	s.Require().NoError(err)
	actual, err := png.Decode(bytes.NewReader(decoded))
	s.Require().NoError(err)
	s.Equal(color.NRGBAModel.Convert(img.At(0, 0)), color.NRGBAModel.Convert(actual.At(0, 0)))
	lookups := source.Stats().Lookups
	for range 20 {
		s.Equal(loaded, source.URL("", path))
	}
	s.Equal(lookups, source.Stats().Lookups, "cache hits do not resolve paths again")
	for n := range Capacity + 10 {
		source.URL(fmt.Sprintf("missing-icon-%d", n), "")
	}
	s.Equal(Capacity, source.Stats().Entries)
	s.LessOrEqual(source.Stats().Bytes, Capacity*len(fallback))
	before := source.Stats().Lookups
	s.Equal(loaded, source.URL("", path))
	s.Equal(before+1, source.Stats().Lookups, "evicted source is resolved again")
	runtime.GC()
}
