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
	"github.com/woozymasta/transitext/providers/yandexfree"
	"runix/internal/networksettings"
	"runix/internal/translationwire"
)

const translationRequestID = "runix-translation"

type yandexAdapter struct {
	translator transitext.Translator
}

type bingAdapter struct {
	translator transitext.Translator
}

// makeAdapters constructs admitted providers with independently guarded clients.
func makeAdapters(applicationClient *http.Client) (map[string]adapter, func(), error) {
	if applicationClient == nil || applicationClient.Transport == nil {
		return nil, nil, errors.New("translation transport is unavailable")
	}
	yandexBase := networksettings.NewDirectClient()
	if yandexBase == nil || yandexBase.Transport == nil {
		return nil, nil, errors.New("translation transport is unavailable")
	}
	yandexClient := guardedYandexClient(yandexBase)
	yandexTranslator := yandexfree.New(yandexfree.Options{
		HTTPClient: yandexClient, MaxItems: 1, MaxChars: 10000, MaxTextChars: 10000,
	})
	bingClient := guardedBingClient(applicationClient)
	bingTranslator := bingfree.New(bingfree.Options{
		HTTPClient: bingClient, MaxItems: 1, MaxChars: 1000, MaxTextChars: 1000,
	})
	return map[string]adapter{
		"yandex":    &yandexAdapter{translator: yandexTranslator},
		"microsoft": &bingAdapter{translator: bingTranslator},
	}, func() {
		yandexClient.CloseIdleConnections()
		yandexBase.CloseIdleConnections()
	}, nil
}

func (a *yandexAdapter) translate(ctx context.Context, source, target, text string) (exchange, error) {
	if a == nil || a.translator == nil || source == "" || target == "" || text == "" || !utf8.ValidString(text) {
		return exchange{}, &Error{Category: InvalidInput}
	}
	if len(text) > 10000 || utf8.RuneCountInString(text) > 5000 {
		return exchange{}, &Error{Category: TooLong}
	}
	request := transitext.Request{
		SourceLang: source, TargetLang: target,
		Items: []transitext.Item{{ID: translationRequestID, Text: text}},
		Batch: transitext.BatchOptions{
			OnOverflow: transitext.OverflowError, MaxItems: 1, MaxChars: 10000, MaxTextChars: 10000,
		},
	}
	ctx = translationwire.WithTargetContext(ctx, target)
	result, err := a.translator.Translate(ctx, request)
	if err != nil {
		return exchange{}, sanitizeAdapterError(ctx, err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != translationRequestID ||
		result.Items[0].Error != nil || strings.TrimSpace(result.Items[0].Text) == "" {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	detected := result.Items[0].DetectedSource
	if detected != "" && !validAdapterLanguage(detected) {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	if !strings.EqualFold(source, "auto") && detected != "" && !strings.EqualFold(source, detected) {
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
	request := transitext.Request{
		SourceLang: source, TargetLang: target,
		Items: []transitext.Item{{ID: translationRequestID, Text: text}},
		Batch: transitext.BatchOptions{
			OnOverflow: transitext.OverflowError, MaxItems: 1, MaxChars: 1000, MaxTextChars: 1000,
		},
	}
	ctx = translationwire.WithTargetContext(ctx, target)
	result, err := a.translator.Translate(ctx, request)
	if err != nil {
		return exchange{}, sanitizeAdapterError(ctx, err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != translationRequestID ||
		result.Items[0].Error != nil || strings.TrimSpace(result.Items[0].Text) == "" {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	detected := result.Items[0].DetectedSource
	if detected != "" && !validAdapterLanguage(detected) {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	if !strings.EqualFold(source, "auto") && detected != "" && !strings.EqualFold(source, detected) {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	return exchange{Text: result.Items[0].Text, Source: detected}, nil
}

func validAdapterLanguage(language string) bool {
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
		case http.StatusForbidden, http.StatusUnauthorized:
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
