package translationprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/woozymasta/transitext"
	"github.com/woozymasta/transitext/providers/bingfree"
	"github.com/woozymasta/transitext/providers/deeplfree"
	"github.com/woozymasta/transitext/providers/googlefree"
	"github.com/woozymasta/transitext/providers/yandexfree"
	"runix/internal/translationwire"
)

const (
	responseLimit  = 1 << 20
	requestTimeout = 12 * time.Second
)

// StatusError contains only safe HTTP status metadata, never a response payload.
type StatusError struct {
	StatusCode int
	RetryAfter string
}

func (e *StatusError) Error() string { return fmt.Sprintf("provider returned HTTP %d", e.StatusCode) }

// Probe admits only a single, bounded request to an explicitly selected endpoint.
type Probe struct {
	translator transitext.Translator
	policy     endpointPolicy
}

// New constructs a provider-specific translator around an owned client and explicit transport.
func New(provider string, transport http.RoundTripper) (*Probe, error) {
	if transport == nil {
		return nil, errors.New("provider transport is required")
	}
	var endpoint endpointPolicy
	switch provider {
	case "google":
		endpoint = endpointPolicy{"translate.googleapis.com", "/translate_a/single", 5000, 5000}
	case "yandex":
		endpoint = endpointPolicy{"translate.yandex.net", "/api/v1/tr.json/translate", 5000, 10000}
	case "deepl":
		endpoint = endpointPolicy{"www2.deepl.com", "/jsonrpc", 5000, 5000}
	case "microsoft":
		endpoint = endpointPolicy{"www.bing.com", "/ttranslatev3", 1000, 1000}
	default:
		return nil, errors.New("unsupported provider")
	}
	var guard http.RoundTripper
	if provider == "microsoft" {
		guard = translationwire.BingTransport(transport)
	} else {
		guard = &guardTransport{next: transport, policy: endpoint}
	}
	client := &http.Client{
		Transport:     guard,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	switch provider {
	case "google":
		p := googlefree.New(googlefree.Options{
			HTTPClient: client, MaxItems: 1, MaxChars: 5000, MaxTextChars: 5000, Concurrency: 1,
		})
		return &Probe{translator: p, policy: endpoint}, nil
	case "yandex":
		p := yandexfree.New(yandexfree.Options{HTTPClient: client, MaxItems: 1, MaxChars: 10000, MaxTextChars: 10000})
		return &Probe{translator: p, policy: endpoint}, nil
	case "microsoft":
		p := bingfree.New(bingfree.Options{HTTPClient: client, MaxItems: 1, MaxChars: 1000, MaxTextChars: 1000})
		return &Probe{translator: p, policy: endpoint}, nil
	default:
		p := deeplfree.New(deeplfree.Options{HTTPClient: client, MaxItems: 1, MaxChars: 5000, MaxTextChars: 5000})
		return &Probe{translator: p, policy: endpoint}, nil
	}
}

// Translate submits exactly one item with fixed overflow behavior and validates the result.
func (p *Probe) Translate(ctx context.Context, source, target, text string) (transitext.TranslatedItem, error) {
	if p == nil || p.translator == nil {
		return transitext.TranslatedItem{}, errors.New("probe is unavailable")
	}
	if source == "" || target == "" || text == "" || !utf8.ValidString(text) {
		return transitext.TranslatedItem{}, errors.New("invalid probe input")
	}
	policy := p.policy
	if utf8.RuneCountInString(text) > policy.runeLimit || len(text) > policy.byteLimit {
		return transitext.TranslatedItem{}, errors.New("input exceeds provider limit")
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	const id = "admission-probe"
	request := transitext.Request{
		SourceLang: source,
		TargetLang: target,
		Items:      []transitext.Item{{ID: id, Text: text}},
		Batch: transitext.BatchOptions{
			OnOverflow: transitext.OverflowError, MaxItems: 1,
			MaxChars: policy.byteLimit, MaxTextChars: policy.byteLimit,
		},
	}
	ctx = translationwire.WithTargetContext(ctx, target)
	requestCtx := context.WithValue(ctx, targetContextKey{}, target)
	result, err := p.translator.Translate(requestCtx, request)
	if ctx.Err() != nil {
		return transitext.TranslatedItem{}, ctx.Err()
	}
	if err != nil {
		return transitext.TranslatedItem{}, safeError(err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != id || result.Items[0].Error != nil ||
		strings.TrimSpace(result.Items[0].Text) == "" {
		return transitext.TranslatedItem{}, errors.New("provider returned an invalid result")
	}
	if result.Items[0].DetectedSource != "" && !validLanguage(result.Items[0].DetectedSource) {
		return transitext.TranslatedItem{}, errors.New("provider returned an invalid detected source")
	}
	if strings.EqualFold(source, "auto") && !validLanguage(result.Items[0].DetectedSource) {
		return transitext.TranslatedItem{}, errors.New("provider did not detect the source language")
	}
	if source != "" && !strings.EqualFold(source, "auto") && result.Items[0].DetectedSource != "" &&
		!strings.EqualFold(source, result.Items[0].DetectedSource) {
		return transitext.TranslatedItem{}, errors.New("provider detected a different source language")
	}
	return result.Items[0], nil
}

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

func safeError(err error) error {
	var status *StatusError
	if errors.As(err, &status) {
		return status
	}
	var wireStatus *translationwire.StatusError
	if errors.As(err, &wireStatus) {
		return &StatusError{StatusCode: wireStatus.StatusCode, RetryAfter: wireStatus.RetryAfter}
	}
	var invalid translationwire.InvalidResponseError
	if errors.As(err, &invalid) {
		return invalid
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var upstreamURL *url.Error
	if errors.As(err, &upstreamURL) {
		return errNetworkFailure
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		return errNetworkFailure
	}
	return errors.New("provider request failed")
}

var errNetworkFailure = errors.New("provider network request failed")

type targetContextKey struct{}

type (
	endpointPolicy struct {
		host, path           string
		runeLimit, byteLimit int
	}
	guardTransport struct {
		next   http.RoundTripper
		policy endpointPolicy
	}
)

func (t *guardTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, t.policy.host) || req.URL.Path != t.policy.path {
		return nil, errors.New("blocked provider recipient")
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Body == nil {
		return nil, errors.New("invalid provider response")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil {
		return nil, errors.New("provider response read failed")
	}
	if len(body) > responseLimit {
		return nil, errors.New("provider response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{StatusCode: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	}
	target, _ := req.Context().Value(targetContextKey{}).(string)
	if err := validateRaw(t.policy.host, body, target); err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}

func validateRaw(host string, body []byte, target string) error {
	switch host {
	case "translate.googleapis.com":
		var rows []any
		if json.Unmarshal(body, &rows) != nil || len(rows) == 0 {
			return errors.New("malformed provider response")
		}
		segments, ok := rows[0].([]any)
		if !ok || len(segments) == 0 {
			return errors.New("malformed provider response")
		}
		for _, raw := range segments {
			segment, ok := raw.([]any)
			if !ok || len(segment) < 2 {
				return errors.New("malformed provider response")
			}
			if _, ok = segment[0].(string); !ok {
				return errors.New("malformed provider response")
			}
			if _, ok = segment[1].(string); !ok {
				return errors.New("malformed provider response")
			}
		}
		if len(rows) > 2 {
			detected, ok := rows[2].(string)
			if !ok || !validLanguage(detected) {
				return errors.New("malformed provider response")
			}
		}
	case "translate.yandex.net":
		return translationwire.ValidateYandexBody(body, target)
	case "www2.deepl.com":
		var d struct {
			Error  json.RawMessage            `json:"error"`
			Result map[string]json.RawMessage `json:"result"`
		}
		if json.Unmarshal(body, &d) != nil || len(d.Result) == 0 || (len(d.Error) != 0 && string(d.Error) != "null") {
			return errors.New("malformed provider response")
		}
		var texts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(d.Result["texts"], &texts) != nil || len(texts) != 1 ||
			strings.TrimSpace(texts[0].Text) == "" {
			return errors.New("malformed provider response")
		}
	}
	return nil
}
