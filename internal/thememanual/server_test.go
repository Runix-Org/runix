package thememanual

import (
	"html"
	"io"
	"net/http"
	"strings"
	"testing"

	"runix/internal/theme"

	"github.com/stretchr/testify/suite"
)

type manualSuite struct{ suite.Suite }

func (s *manualSuite) TestServedExampleCreatesAValidTheme() {
	var server Server
	defer func() { s.NoError(server.Close()) }()
	address, err := server.URL()
	s.Require().NoError(err)
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, address, nil)
	s.Require().NoError(err)
	response, err := http.DefaultClient.Do(request)
	s.Require().NoError(err)
	defer response.Body.Close()
	s.Require().Equal(http.StatusOK, response.StatusCode)
	s.Equal("text/html; charset=utf-8", response.Header.Get("Content-Type"))
	body, err := io.ReadAll(response.Body)
	s.Require().NoError(err)
	_, example, found := strings.Cut(string(body), `<code id="theme-example">`)
	s.Require().True(found, "the served page needs a copyable theme example")
	example, _, found = strings.Cut(example, "</code>")
	s.Require().True(found)
	parsed, err := theme.Parse([]byte(html.UnescapeString(example)))
	s.Require().NoError(err, "the help example must be usable as a theme file")
	s.Equal(theme.Dark, parsed.Appearance)
	s.Equal("My Dark Theme", parsed.Name)
	styleURL := strings.TrimSuffix(address, "index.html") + "style.css"
	styleRequest, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, styleURL, nil)
	s.Require().NoError(err)
	styleResponse, err := http.DefaultClient.Do(styleRequest)
	s.Require().NoError(err)
	defer styleResponse.Body.Close()
	s.Equal(http.StatusOK, styleResponse.StatusCode)
	s.Equal("text/css; charset=utf-8", styleResponse.Header.Get("Content-Type"))
}

func TestManualSuite(t *testing.T) { suite.Run(t, new(manualSuite)) }
