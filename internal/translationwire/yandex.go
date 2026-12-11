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

	"runix/internal/translationlanguage"
)

const responseLimit = 1 << 20

var yandexCapabilities = translationlanguage.ForProvider("yandex")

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
	source, err := validateYandexDirection(body, target)
	if err != nil {
		return nil, err
	}
	if detected, _ := req.Context().Value(detectedSourceContextKey{}).(*string); detected != nil && source != "" {
		*detected = source
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}

// ValidateYandexBody validates completeness and the returned language pair.
func ValidateYandexBody(body []byte, target string) error {
	_, err := validateYandexDirection(body, target)
	return err
}

// validateYandexDirection returns the raw detected source when the response has one.
func validateYandexDirection(body []byte, target string) (string, error) {
	if !utf8.Valid(body) {
		return "", InvalidResponseError{}
	}
	var payload struct {
		Code *int     `json:"code"`
		Text []string `json:"text"`
		Lang string   `json:"lang"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Code == nil || *payload.Code != 200 ||
		len(payload.Text) != 1 || strings.TrimSpace(payload.Text[0]) == "" {
		return "", InvalidResponseError{}
	}
	if payload.Lang == "" {
		return "", nil
	}
	capabilities := yandexCapabilities
	requestedTarget := capabilities.TargetCode(target)
	// transitext v0.1.2 applies these request patches after TargetCode mapping.
	// Compare response metadata with the final endpoint code, not the pre-patch input.
	switch requestedTarget {
	case "pt-PT":
		requestedTarget = "pt"
	case "pt":
		requestedTarget = "pt-BR"
	case "zh-CN":
		requestedTarget = "zh"
	}
	requestedTarget = capabilities.NormalizeTarget(requestedTarget)
	var detectedSource string
	matches := 0
	for separator := 1; separator < len(payload.Lang); separator++ {
		if payload.Lang[separator] != '-' {
			continue
		}
		source, destination := payload.Lang[:separator], payload.Lang[separator+1:]
		if !validLanguage(source) || !validLanguage(destination) {
			continue
		}
		normalizedTarget := capabilities.NormalizeTarget(destination)
		if normalizedTarget == "" || requestedTarget != "" && normalizedTarget != requestedTarget {
			continue
		}
		detectedSource = source
		matches++
	}
	if matches != 1 {
		return "", InvalidResponseError{}
	}
	return detectedSource, nil
}

// WithTargetContext associates the requested target with an upstream operation context.
func WithTargetContext(ctx context.Context, target string) context.Context {
	return context.WithValue(ctx, targetContextKey{}, target)
}

// WithDetectedSourceContext captures the raw provider detection before upstream parsing.
func WithDetectedSourceContext(ctx context.Context) (context.Context, *string) {
	detected := new(string)
	return context.WithValue(ctx, detectedSourceContextKey{}, detected), detected
}

type targetContextKey struct{}

type detectedSourceContextKey struct{}

func validLanguage(language string) bool {
	if language == "" || len(language) > 32 {
		return false
	}
	segmentLength := 0
	firstSegment := true
	for _, r := range language {
		if r == '-' {
			if segmentLength == 0 || segmentLength > 8 {
				return false
			}
			segmentLength = 0
			firstSegment = false
			continue
		}
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
		if firstSegment && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
		segmentLength++
	}
	return segmentLength > 0 && segmentLength <= 8
}
