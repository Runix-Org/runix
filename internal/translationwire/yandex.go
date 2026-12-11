package translationwire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

const responseLimit = 1 << 20

// InvalidResponseError marks bounded responses that cannot be trusted as translations.
type InvalidResponseError struct{}

func (InvalidResponseError) Error() string    { return "invalid provider response" }
func (InvalidResponseError) InvalidResponse() {}

// StatusError contains safe HTTP metadata only; it never retains a response body or URL.
type StatusError struct {
	StatusCode int
	RetryAfter string
}

func (e *StatusError) Error() string           { return "provider returned an HTTP status" }
func (e *StatusError) StatusCodeValue() int    { return e.StatusCode }
func (e *StatusError) RetryAfterValue() string { return e.RetryAfter }

// YandexTransport constrains every request and validates the bounded wire response.
func YandexTransport(next http.RoundTripper) http.RoundTripper {
	return yandexTransport{next: next}
}

type yandexTransport struct{ next http.RoundTripper }

func (t yandexTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, "translate.yandex.net") ||
		req.URL.Path != "/api/v1/tr.json/translate" || req.Method != http.MethodPost {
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
		return nil, &StatusError{StatusCode: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil {
		return nil, InvalidResponseError{}
	}
	if len(body) > responseLimit {
		return nil, InvalidResponseError{}
	}
	target, _ := req.Context().Value(targetContextKey{}).(string)
	if err := ValidateYandexBody(body, target); err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}

// ValidateYandexBody validates completeness and the returned language pair.
func ValidateYandexBody(body []byte, target string) error {
	if !utf8.Valid(body) {
		return InvalidResponseError{}
	}
	var payload struct {
		Code *int     `json:"code"`
		Text []string `json:"text"`
		Lang string   `json:"lang"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Code == nil || *payload.Code != 200 ||
		len(payload.Text) != 1 || strings.TrimSpace(payload.Text[0]) == "" {
		return InvalidResponseError{}
	}
	separator := strings.LastIndexByte(payload.Lang, '-')
	if separator <= 0 || separator == len(payload.Lang)-1 || !validLanguage(payload.Lang[:separator]) ||
		!validLanguage(payload.Lang[separator+1:]) ||
		(target != "" && !strings.EqualFold(payload.Lang[separator+1:], target)) {
		return InvalidResponseError{}
	}
	return nil
}

// WithTargetContext associates the requested target with an upstream operation context.
func WithTargetContext(ctx context.Context, target string) context.Context {
	return context.WithValue(ctx, targetContextKey{}, target)
}

type targetContextKey struct{}

func validLanguage(language string) bool {
	if language == "" || len(language) > 32 {
		return false
	}
	for _, r := range language {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '-' {
			return false
		}
	}
	return true
}
