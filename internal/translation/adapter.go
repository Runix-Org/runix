package translation

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/woozymasta/transitext"
	"github.com/woozymasta/transitext/providers/bingfree"
	"github.com/woozymasta/transitext/providers/googlefree"
	"github.com/woozymasta/transitext/providers/yandexfree"
	"runix/internal/translationlanguage"
	"runix/internal/translationwire"
)

const translationRequestID = "runix-translation"

type yandexAdapter struct {
	translator transitext.Translator
}

type bingAdapter struct {
	translator transitext.Translator
}

// makeAdapter constructs a provider around an independently owned, captured client.
func makeAdapter(id string, base *http.Client) (adapter, error) {
	switch id {
	case "yandex":
		return &yandexAdapter{translator: yandexfree.New(yandexfree.Options{
			HTTPClient: guardedYandexClient(base), MaxItems: 1, MaxChars: 10000, MaxTextChars: 10000,
		})}, nil
	case "microsoft":
		return &bingAdapter{translator: bingfree.New(bingfree.Options{
			HTTPClient: guardedBingClient(base), MaxItems: 1, MaxChars: 1000, MaxTextChars: 1000,
		})}, nil
	case "google":
		return &googleAdapter{translator: googlefree.New(googlefree.Options{
			HTTPClient: guardedGoogleClient(base), MaxItems: 1, MaxChars: 5000, MaxTextChars: 5000, Concurrency: 1,
		})}, nil
	default:
		return nil, &Error{Category: Unavailable}
	}
}

func (a *yandexAdapter) translate(ctx context.Context, source, target, text string) (exchange, error) {
	if a == nil || a.translator == nil || source == "" || target == "" || text == "" || !utf8.ValidString(text) {
		return exchange{}, &Error{Category: InvalidInput}
	}
	if len(text) > 10000 || utf8.RuneCountInString(text) > 5000 {
		return exchange{}, &Error{Category: TooLong}
	}
	requestSource, requestTarget, err := adapterLanguages(ctx, "yandex", source, target)
	if err != nil {
		return exchange{}, err
	}
	request := transitext.Request{
		SourceLang: requestSource, TargetLang: requestTarget,
		Items: []transitext.Item{{ID: translationRequestID, Text: text}},
		Batch: transitext.BatchOptions{
			OnOverflow: transitext.OverflowError, MaxItems: 1, MaxChars: 10000, MaxTextChars: 10000,
		},
	}
	ctx = translationwire.WithTargetContext(ctx, target)
	ctx, rawDetected := translationwire.WithDetectedSourceContext(ctx)
	result, err := a.translator.Translate(ctx, request)
	if err != nil {
		return exchange{}, sanitizeAdapterError(ctx, err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != translationRequestID ||
		result.Items[0].Error != nil || strings.TrimSpace(result.Items[0].Text) == "" {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	detectedWire := result.Items[0].DetectedSource
	if *rawDetected != "" {
		detectedWire = *rawDetected
	}
	capabilities := requestCapabilities(ctx, "yandex")
	detected := capabilities.NormalizeSource(detectedWire)
	if source != "auto" && detected != "" && !capabilities.MatchesSource(source, detected) {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	return exchange{Text: result.Items[0].Text, Source: detected}, nil
}

func (a *bingAdapter) translate(ctx context.Context, source, target, text string) (exchange, error) {
	if a == nil || a.translator == nil || source == "" || target == "" || text == "" || !utf8.ValidString(text) {
		return exchange{}, &Error{Category: InvalidInput}
	}
	if len(text) > 1000 {
		return exchange{}, &Error{Category: TooLong}
	}
	requestSource, requestTarget, err := adapterLanguages(ctx, "microsoft", source, target)
	if err != nil {
		return exchange{}, err
	}
	request := transitext.Request{
		SourceLang: requestSource, TargetLang: requestTarget,
		Items: []transitext.Item{{ID: translationRequestID, Text: text}},
		Batch: transitext.BatchOptions{
			OnOverflow: transitext.OverflowError, MaxItems: 1, MaxChars: 1000, MaxTextChars: 1000,
		},
	}
	ctx = translationwire.WithTargetContext(ctx, requestTarget)
	result, err := a.translator.Translate(ctx, request)
	if err != nil {
		return exchange{}, sanitizeAdapterError(ctx, err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != translationRequestID ||
		result.Items[0].Error != nil || strings.TrimSpace(result.Items[0].Text) == "" {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	capabilities := requestCapabilities(ctx, "microsoft")
	detected := capabilities.NormalizeSource(result.Items[0].DetectedSource)
	if source != "auto" && detected != "" && !capabilities.MatchesSource(source, detected) {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	return exchange{Text: result.Items[0].Text, Source: detected}, nil
}

func adapterLanguages(ctx context.Context, provider, source, target string) (string, string, error) {
	capabilities := requestCapabilities(ctx, provider)
	wireTarget := capabilities.TargetCode(target)
	if wireTarget == "" {
		return "", "", &Error{Category: Unsupported}
	}
	wireSource := "auto"
	if source != "auto" {
		wireSource = capabilities.SourceCode(source)
		if wireSource == "" {
			return "", "", &Error{Category: Unsupported}
		}
	}
	return wireSource, wireTarget, nil
}

type capabilityContextKey struct{}

func requestCapabilities(ctx context.Context, provider string) translationlanguage.Capabilities {
	if capabilities, ok := ctx.Value(capabilityContextKey{}).(translationlanguage.Capabilities); ok {
		return capabilities
	}
	return builtinCapabilities[provider]
}

func sanitizeAdapterError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Category: Timeout}
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Category: Cancelled}
	}
	var invalid translationwire.InvalidResponseError
	if errors.As(err, &invalid) {
		return &Error{Category: InvalidResponse}
	}
	var status *translationwire.StatusError
	if errors.As(err, &status) {
		switch status.StatusCode {
		case http.StatusTooManyRequests:
			return &Error{Category: RateLimited, RetryAfter: parseRetryAfter(status.RetryAfter)}
		case http.StatusForbidden, http.StatusUnauthorized, http.StatusUnavailableForLegalReasons:
			return &Error{Category: AccessDenied}
		case http.StatusBadRequest:
			return &Error{Category: Unsupported}
		case http.StatusRequestEntityTooLarge:
			return &Error{Category: TooLong}
		default:
			if status.StatusCode < 400 {
				return &Error{Category: InvalidResponse}
			}
		}
	}
	return &Error{Category: Network}
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	seconds, err := strconv.ParseUint(value, 10, 64)
	if err == nil {
		const maxDelay = time.Duration(1<<63 - 1)
		if seconds > uint64(maxDelay/time.Second) {
			return maxDelay
		}
		return time.Duration(seconds) * time.Second
	}
	if date, dateErr := http.ParseTime(value); dateErr == nil {
		if delay := time.Until(date); delay > 0 {
			return delay
		}
	}
	return 0
}
