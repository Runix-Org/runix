package product

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"runix/internal/calculator"
	"runix/internal/notifications"
	"runix/internal/preferences"
)

// startCurrencyService keeps enabled updates alive while the window is hidden.
// Default-Off construction does not probe the optional calculator runtime.
func startCurrencyService(
	runtime *calculator.Runtime, settings, metadata preferences.Values,
	client *http.Client, beforeRefresh func(context.Context) error, publisher *notifications.Service,
	onCommit func(uint64), onChange func(),
) *calculator.CurrencyService {
	feedback := &currencyFeedback{
		publisher: publisher, runtime: runtime, operations: make(map[uint64]uint64),
	}
	service, err := calculator.NewCurrencyService(runtime, settings, metadata, calculator.CurrencyOptions{
		Client: client, OnCommit: onCommit, OnChange: onChange, OnOperation: feedback.operation,
		OnError: feedback.backgroundError, BeforeRefresh: beforeRefresh,
	})
	feedback.mu.Lock()
	feedback.currency = service
	feedback.mu.Unlock()
	if err != nil {
		const summary = "Could not load currency update settings"
		fmt.Fprintf(os.Stderr, "%s: %v\n", summary, err)
		publisher.Create(notifications.Message{
			Source: "calculator", Group: "settings", Severity: notifications.Error, Title: summary,
			SessionDetails: err.Error(),
		})
	}
	return service
}
