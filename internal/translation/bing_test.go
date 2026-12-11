package translation

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/woozymasta/transitext/providers/bingfree"
)

type bingAdapterSuite struct{ suite.Suite }

func TestBingAdapterSuite(t *testing.T) { suite.Run(t, new(bingAdapterSuite)) }

func bingTranslator(client *http.Client) *bingAdapter {
	return &bingAdapter{translator: bingfree.New(bingfree.Options{
		HTTPClient: client, MaxItems: 1, MaxChars: 1000, MaxTextChars: 1000,
	})}
}

func (s *bingAdapterSuite) TestStatusDoesNotTriggerLegacyRequestAndIsSafe() {
	calls := 0
	client := guardedBingClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method == http.MethodGet {
			return response(http.StatusOK, `var params_AbusePreventionHelper = [1,"token",3600000]; IG:"group"`), nil
		}
		return response(http.StatusBadRequest, "secret provider details"), nil
	})})
	_, err := bingTranslator(client).translate(context.Background(), "en", "ru", "text")
	s.Require().Equal(2, calls)
	s.Equal(&Error{Category: Unsupported}, err)
	s.NotContains(err.Error(), "secret")
}

func (s *bingAdapterSuite) TestInputTargetAndOptionalSourceTransliteration() {
	calls := 0
	client := guardedBingClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method == http.MethodGet {
			return response(http.StatusOK, `var params_AbusePreventionHelper = [1,"token",3600000]; IG:"group"`), nil
		}
		body, err := io.ReadAll(req.Body)
		s.Require().NoError(err)
		form, err := url.ParseQuery(string(body))
		s.Require().NoError(err)
		s.Equal("Привет", form.Get("text"))
		s.Equal("en", form.Get("to"))
		return response(http.StatusOK,
			`[{"translations":[{"text":"Hello","to":"en"}],"detectedLanguage":{"language":"ru"}},`+
				`{"inputTransliteration":"Privet","script":"Latn"}]`), nil
	})})
	result, err := bingTranslator(client).translate(context.Background(), "auto", "en", "Привет")
	s.Require().NoError(err)
	s.Equal(exchange{Text: "Hello", Source: "ru"}, result)
	s.Equal(2, calls)
}

func (s *bingAdapterSuite) TestMissingDestinationDoesNotInventMetadata() {
	client := guardedBingClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return response(http.StatusOK, `var params_AbusePreventionHelper = [1,"token",3600000]; IG:"group"`), nil
		}
		body, err := io.ReadAll(req.Body)
		s.Require().NoError(err)
		form, err := url.ParseQuery(string(body))
		s.Require().NoError(err)
		s.Equal("pt-PT", form.Get("to"))
		return response(http.StatusOK,
			`[{"translations":[{"text":"Hello"}],"detectedLanguage":{"language":"es-419"}}]`), nil
	})})
	result, err := bingTranslator(client).translate(context.Background(), "auto", "pt-PT", "こんにちは")
	s.Require().NoError(err)
	s.Equal(exchange{Text: "Hello", Source: "es-419"}, result)
}

func (s *bingAdapterSuite) TestMalformedDetectionFails() {
	client := guardedBingClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return response(http.StatusOK, `var params_AbusePreventionHelper = [1,"token",3600000]; IG:"group"`), nil
		}
		return response(http.StatusOK,
			`[{"translations":[{"text":"Hello","to":"en"}],"detectedLanguage":{"language":"bad?"}}]`), nil
	})})
	_, err := bingTranslator(client).translate(context.Background(), "auto", "en", "text")
	s.Equal(&Error{Category: InvalidResponse}, err)
}

func (s *bingAdapterSuite) TestInputLimitsBytesAndCodepoints() {
	calls := 0
	adapter := bingTranslator(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return response(http.StatusForbidden, "unexpected request"), nil
	})})
	_, err := adapter.translate(context.Background(), "en", "ru", strings.Repeat("a", 1001))
	s.Equal(&Error{Category: TooLong}, err)
	_, err = adapter.translate(context.Background(), "en", "ru", strings.Repeat("🌍", 251))
	s.Equal(&Error{Category: TooLong}, err)
	s.Zero(calls)
}
