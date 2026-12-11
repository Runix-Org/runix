package translation

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/suite"
	"github.com/woozymasta/transitext/providers/googlefree"
)

type googleAdapterSuite struct{ suite.Suite }

func TestGoogleAdapterSuite(t *testing.T) { suite.Run(t, new(googleAdapterSuite)) }

func (s *googleAdapterSuite) TestChineseVariantWireTargetAndMissingDetection() {
	client := guardedGoogleClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			s.Equal(http.MethodGet, req.Method)
			s.Equal("translate.googleapis.com", req.URL.Host)
			query, err := url.ParseQuery(req.URL.RawQuery)
			s.Require().NoError(err)
			s.Equal("auto", query.Get("sl"))
			s.Equal("zh-TW", query.Get("tl"))
			return response(http.StatusOK, `[[["你好","hello",null]],null,null]`), nil
		}),
	})
	adapter := &googleAdapter{translator: googlefree.New(googlefree.Options{
		HTTPClient: client, MaxItems: 1, MaxChars: 5000, MaxTextChars: 5000, Concurrency: 1,
	})}
	result, err := adapter.translate(context.Background(), "auto", "zh-Hant", "hello")
	s.Require().NoError(err)
	s.Equal(exchange{Text: "你好"}, result)
}
