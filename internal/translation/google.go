package translation

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/woozymasta/transitext"
	"runix/internal/translationwire"
)

type googleAdapter struct{ translator transitext.Translator }

func guardedGoogleClient(base *http.Client) *http.Client {
	client := *base
	paced := &pacedTransport{next: translationwire.GoogleTransport(base.Transport), token: make(chan struct{}, 1)}
	paced.token <- struct{}{}
	client.Transport = paced
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func (a *googleAdapter) translate(ctx context.Context, source, target, text string) (exchange, error) {
	if a == nil || a.translator == nil || source == "" || target == "" || text == "" || !utf8.ValidString(text) {
		return exchange{}, &Error{Category: InvalidInput}
	}
	if len(text) > 5000 || utf8.RuneCountInString(text) > 5000 {
		return exchange{}, &Error{Category: TooLong}
	}
	requestSource, requestTarget, mapErr := adapterLanguages(ctx, "google", source, target)
	if mapErr != nil {
		return exchange{}, mapErr
	}
	result, err := a.translator.Translate(ctx, transitext.Request{
		SourceLang: requestSource, TargetLang: requestTarget,
		Items: []transitext.Item{{ID: translationRequestID, Text: text}},
		Batch: transitext.BatchOptions{
			OnOverflow: transitext.OverflowError, MaxItems: 1, MaxChars: 5000, MaxTextChars: 5000,
		},
	})
	if err != nil {
		return exchange{}, sanitizeAdapterError(ctx, err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != translationRequestID ||
		result.Items[0].Error != nil || strings.TrimSpace(result.Items[0].Text) == "" {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	item := result.Items[0]
	capabilities := requestCapabilities(ctx, "google")
	detected := capabilities.NormalizeSource(item.DetectedSource)
	if source != "auto" && detected != "" && !capabilities.MatchesSource(source, detected) {
		return exchange{}, &Error{Category: InvalidResponse}
	}
	return exchange{Text: item.Text, Source: detected}, nil
}
