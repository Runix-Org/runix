package branding

import (
	"runtime"
	"strings"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/stretchr/testify/suite"
)

type IconSuite struct{ suite.Suite }

func TestIconSuite(t *testing.T) { suite.Run(t, new(IconSuite)) }

func (s *IconSuite) TestFixedColorsPreserveTransparentLens() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	app := qt.NewQApplication([]string{"branding-test", "-platform", "offscreen"})
	defer app.Delete()
	for _, color := range []string{"#168D7D", "#65D8BF", "#087F6D", "#E6E9EE", "#343B46"} {
		s.Run(color, func() {
			icon := NewIcon(color)
			defer icon.Delete()
			pixmap := icon.PixmapWithExtent(128)
			defer pixmap.Delete()
			image := pixmap.ToImage()
			defer image.Delete()
			stroke := image.PixelColor(75, 13)
			defer stroke.Delete()
			s.True(strings.EqualFold(color, stroke.Name()))
			s.Equal(255, stroke.Alpha())
			for _, point := range [][2]int{{0, 0}, {50, 53}} {
				pixel := image.PixelColor(point[0], point[1])
				s.Zero(pixel.Alpha(), "background and lens remain transparent")
				pixel.Delete()
			}
		})
	}
}
