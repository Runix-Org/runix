package calculator

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"io/fs"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/data/manual"
)

var (
	manualExample   = regexp.MustCompile(`<div class="example"([^>]*)>(.*?)</div>`)
	manualAttribute = regexp.MustCompile(`data-([a-z]+)="([^"]*)"`)
	manualOutput    = regexp.MustCompile(`(?s)<output>(.*?)</output>`)
)

type manualSuite struct{ suite.Suite }

func TestManualSuite(t *testing.T) { suite.Run(t, new(manualSuite)) }

func (s *manualSuite) SetupTest() {
	s.T().Setenv("LC_ALL", "C")
	s.T().Setenv("XDG_CACHE_HOME", s.T().TempDir())
	s.T().Setenv("XDG_DATA_HOME", s.T().TempDir())
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	Shared().Close()
	s.T().Cleanup(Shared().Close)
}

func (s *manualSuite) loadCurrencyFixtures() {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "eurofxref-daily.xml"):
			_, _ = io.WriteString(w, `<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" `+
				`xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube><Cube time="2026-11-27">`+
				`<Cube currency="USD" rate="2"/></Cube></Cube></gesmes:Envelope>`)
		case r.URL.Path == "/v2/prices/BTC-EUR/spot":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{
				"amount": "2", "base": "BTC", "currency": "EUR",
			}})
		default:
			http.Error(w, "fixture unavailable", http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	localURL, err := url.Parse(server.URL)
	s.Require().NoError(err)
	sources, err := Shared().CurrencySources()
	s.Require().NoError(err)
	selected := make([]RateSource, 0, 2)
	for _, source := range sources {
		if source.Index == 1 || source.Index == 2 {
			selected = append(selected, source)
		}
	}
	s.Require().Len(selected, 2)
	client := server.Client()
	client.Transport = currencyFixtureTransport{base: client.Transport, url: localURL}
	service, err := NewCurrencyService(
		Shared(), currencyPolicyFixture(s.T(), s.T().TempDir()),
		currencyMetadataFixture(s.T(), s.T().TempDir()), CurrencyOptions{
			Client:  client,
			sources: func() ([]RateSource, error) { return selected, nil },
		})
	s.Require().NoError(err)
	defer service.Close()
	s.Require().NoError(service.Refresh(s.T().Context()))
}

func (s *manualSuite) TestPublishedExamplesAreEligibleAndMeaningful() {
	page, err := fs.ReadFile(manual.Calculator, "index.html")
	s.Require().NoError(err)
	matches := manualExample.FindAllSubmatch(page, -1)
	s.Require().NotEmpty(matches)
	s.loadCurrencyFixtures()
	for _, match := range matches {
		attrs := make(map[string]string)
		for _, attr := range manualAttribute.FindAllSubmatch(match[1], -1) {
			attrs[string(attr[1])] = html.UnescapeString(string(attr[2]))
		}
		input := attrs["input"]
		outputMatch := manualOutput.FindSubmatch(match[2])
		s.Require().NotNil(outputMatch, input)
		printed := html.UnescapeString(string(outputMatch[1]))
		s.Run(input, func() {
			before := time.Now()
			result := Shared().EvaluateQuery(context.Background(), input)
			after := time.Now()
			s.Require().Equal(IntentEligible, result.Reason, "%+v", result)
			s.Require().NotEmpty(result.CopyAnswer)
			if expected := attrs["expect"]; expected != "" {
				s.Equal(expected, result.CopyAnswer)
			}
			s.T().Logf("%s => %s (approximate=%t)", input, result.CopyAnswer, result.Approximate)
			switch {
			case attrs["random"] == "integer:1:6":
				value, parseErr := strconv.Atoi(result.CopyAnswer)
				s.Require().NoError(parseErr)
				s.GreaterOrEqual(value, 1)
				s.LessOrEqual(value, 6)
			case attrs["random"] == "nonnegative-integer":
				value, parseErr := strconv.Atoi(result.CopyAnswer)
				s.Require().NoError(parseErr)
				s.GreaterOrEqual(value, 0)
			case attrs["date"] == "today":
				var offsets [3]int
				for index, key := range [...]string{"years", "months", "days"} {
					if text := attrs[key]; text != "" {
						offset, parseErr := strconv.Atoi(text)
						s.Require().NoError(parseErr)
						offsets[index] = offset
					}
				}
				s.Contains(
					[]string{
						before.AddDate(offsets[0], offsets[1], offsets[2]).Format("2006-01-02"),
						after.AddDate(offsets[0], offsets[1], offsets[2]).Format("2006-01-02"),
					},
					strings.Trim(result.CopyAnswer, `"`),
				)
			case attrs["date"] == "now":
				value, parseErr := time.ParseInLocation(
					"2006-01-02T15:04:05", strings.Trim(result.CopyAnswer, `"`), time.Local,
				)
				s.Require().NoError(parseErr)
				var offset time.Duration
				if shift := attrs["shift"]; shift != "" {
					var shiftErr error
					offset, shiftErr = time.ParseDuration(shift)
					s.Require().NoError(shiftErr)
				}
				s.WithinDuration(before.Add(offset), value, after.Sub(before)+time.Second)
			case attrs["date"] == "timestamp":
				value, ok := new(big.Rat).SetString(strings.Trim(result.CopyAnswer, `"`))
				s.Require().True(ok)
				seconds, _ := value.Float64()
				s.InDelta(float64(before.UnixMilli())/1000, seconds, after.Sub(before).Seconds()+1)
			case attrs["date"] == "hours":
				value, ok := new(big.Rat).SetString(result.CopyAnswer)
				s.Require().True(ok)
				hour, _ := new(big.Rat).SetString("0")
				day, _ := new(big.Rat).SetString("24")
				s.GreaterOrEqual(value.Cmp(hour), 0)
				s.Less(value.Cmp(day), 0)
			default:
				s.Equal(printed, result.CopyAnswer)
			}
			if approximate, ok := attrs["approx"]; ok {
				s.Equal(approximate == "true", result.Approximate)
			}
			if attrs["currency"] == "true" {
				s.True(result.CurrencyUsed)
				s.NotEmpty(result.CurrencySources)
				source, parseErr := strconv.Atoi(attrs["sources"])
				s.Require().NoError(parseErr)
				s.Require().Len(result.CurrencySources, 1)
				s.Equal(source, result.CurrencySources[0].Index)
			}
			if wrong := attrs["wrong"]; wrong != "" {
				s.NotEqual(IntentEligible, Shared().EvaluateQuery(context.Background(), wrong).Reason)
			}
		})
	}
}
