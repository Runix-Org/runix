package calculatormanual

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
)

type ServerSuite struct {
	suite.Suite
	server Server
	url    string
}

func (s *ServerSuite) SetupTest() {
	s.server = Server{}
	url, err := s.server.URL()
	s.Require().NoError(err)
	s.url = url
}

func (s *ServerSuite) TearDownTest() {
	s.Require().NoError(s.server.Close())
}

func (s *ServerSuite) TestServesOnlyAllowlistedAssetsWithSecurityHeaders() {
	client := &http.Client{}
	for _, name := range []string{"index.html", "style.css"} {
		s.Run(name, func() {
			request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet,
				strings.TrimSuffix(s.url, "index.html")+name, nil)
			s.Require().NoError(err)
			response, err := client.Do(request)
			s.Require().NoError(err)
			defer response.Body.Close()
			s.Equal(http.StatusOK, response.StatusCode)
			expectedType := "text/html; charset=utf-8"
			if name == "style.css" {
				expectedType = "text/css; charset=utf-8"
			}
			s.Equal(expectedType, response.Header.Get("Content-Type"))
			s.Empty(response.Header.Get("Access-Control-Allow-Origin"))
			s.Equal("nosniff", response.Header.Get("X-Content-Type-Options"))
			s.Equal("no-referrer", response.Header.Get("Referrer-Policy"))
			s.Equal("DENY", response.Header.Get("X-Frame-Options"))
			s.Contains(response.Header.Get("Content-Security-Policy"), "default-src 'none'")
			body, readErr := io.ReadAll(response.Body)
			s.Require().NoError(readErr)
			s.NotEmpty(body)
		})
	}
	base := strings.TrimSuffix(s.url, "index.html")
	for _, target := range []string{
		"", "../", "%2e%2e/index.html", "secret", "index.html/extra", "manual.json", "server.go",
	} {
		request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, base+target, nil)
		s.Require().NoError(err)
		response, err := client.Do(request)
		s.Require().NoError(err)
		response.Body.Close()
		s.Equal(http.StatusNotFound, response.StatusCode, target)
	}
}

func (s *ServerSuite) TestRejectsWrongHostAndMethods() {
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, s.url, nil)
	s.Require().NoError(err)
	request.Host = "localhost"
	response, err := http.DefaultClient.Do(request)
	s.Require().NoError(err)
	response.Body.Close()
	s.Equal(http.StatusMisdirectedRequest, response.StatusCode)

	request, err = http.NewRequestWithContext(s.T().Context(), http.MethodPost, s.url, nil)
	s.Require().NoError(err)
	response, err = http.DefaultClient.Do(request)
	s.Require().NoError(err)
	response.Body.Close()
	s.Equal(http.StatusMethodNotAllowed, response.StatusCode)
	s.Equal("GET, HEAD", response.Header.Get("Allow"))
}

func (s *ServerSuite) TestHeadAndURLReuse() {
	again, err := s.server.URL()
	s.Require().NoError(err)
	s.Equal(s.url, again)
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodHead, s.url, nil)
	s.Require().NoError(err)
	response, err := http.DefaultClient.Do(request)
	s.Require().NoError(err)
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	s.Require().NoError(readErr)
	s.Equal(http.StatusOK, response.StatusCode)
	s.Empty(body)
}

func (s *ServerSuite) TestIndependentServersUseDifferentPrefixes() {
	var other Server
	defer func() {
		s.Require().NoError(other.Close())
	}()
	otherURL, err := other.URL()
	s.Require().NoError(err)
	current, err := url.Parse(s.url)
	s.Require().NoError(err)
	otherParsed, err := url.Parse(otherURL)
	s.Require().NoError(err)
	s.NotEqual(strings.TrimSuffix(current.Path, "/index.html"), strings.TrimSuffix(otherParsed.Path, "/index.html"))
}

func (s *ServerSuite) TestConcurrentURLAndPermanentClose() {
	var group sync.WaitGroup
	results := make(chan error, 40)
	for range 32 {
		group.Add(1)
		go func() {
			defer group.Done()
			url, err := s.server.URL()
			if err != nil {
				return // Close may win this race.
			}
			if url != s.url {
				results <- errors.New("concurrent URL did not reuse listener")
			}
		}()
	}
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := s.server.Close(); err != nil {
				results <- err
			}
		}()
	}
	group.Wait()
	close(results)
	for err := range results {
		s.Error(err)
	}
	_, err := s.server.URL()
	s.Error(err)
}

func TestServerSuite(t *testing.T) {
	suite.Run(t, new(ServerSuite))
}
