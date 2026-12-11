package translationwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

// BingTransport bounds bootstrap and translation responses and prevents upstream 4xx retries.
func BingTransport(next http.RoundTripper) http.RoundTripper {
	return bingTransport{next: next}
}

type bingTransport struct{ next http.RoundTripper }

func (t bingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	bootstrap := req.Method == http.MethodGet && req.URL.Path == "/translator"
	translation := req.Method == http.MethodPost && req.URL.Path == "/ttranslatev3"
	if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, "www.bing.com") ||
		(!bootstrap && !translation) {
		return nil, errors.New("blocked provider recipient")
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Body == nil {
		return nil, InvalidResponseError{}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// The upstream adapter receives an error, not a 4xx response that triggers legacy mode.
		return nil, &StatusError{StatusCode: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil || len(body) > responseLimit {
		return nil, InvalidResponseError{}
	}
	if translation {
		target, _ := req.Context().Value(targetContextKey{}).(string)
		if err := validateBingBody(body, target); err != nil {
			return nil, err
		}
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}

func validateBingBody(body []byte, target string) error {
	if !utf8.Valid(body) {
		return InvalidResponseError{}
	}
	var results []struct {
		Translations []struct {
			Text string `json:"text"`
			To   string `json:"to"`
		} `json:"translations"`
		InputTransliteration *string         `json:"inputTransliteration"`
		Script               *string         `json:"script"`
		DetectedLanguage     json.RawMessage `json:"detectedLanguage"`
	}
	if json.Unmarshal(body, &results) != nil || len(results) < 1 || len(results) > 2 ||
		len(results[0].Translations) != 1 {
		return InvalidResponseError{}
	}
	// Bing appends source transliteration metadata for some scripts; it is not another result.
	if len(results) == 2 && (len(results[1].Translations) != 0 ||
		results[1].InputTransliteration == nil || results[1].Script == nil) {
		return InvalidResponseError{}
	}
	if len(results[0].DetectedLanguage) > 0 && string(results[0].DetectedLanguage) != "null" {
		var detected struct {
			Language string `json:"language"`
		}
		if json.Unmarshal(results[0].DetectedLanguage, &detected) != nil || !validLanguage(detected.Language) {
			return InvalidResponseError{}
		}
	}
	result := results[0].Translations[0]
	if strings.TrimSpace(result.Text) == "" || result.To != "" && !strings.EqualFold(result.To, target) {
		return InvalidResponseError{}
	}
	return nil
}
