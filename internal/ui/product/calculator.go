package product

import (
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
	runtime *calculator.Runtime, client *http.Client, publisher *notifications.Service,
	onCommit func(uint64), onChange func(),
) *calculator.CurrencyService {
	root, err := os.UserConfigDir()
	var service *calculator.CurrencyService
	feedback := &currencyFeedback{
		publisher: publisher, runtime: runtime, operations: make(map[uint64]uint64),
	}
	if err == nil {
		service, err = calculator.NewCurrencyService(runtime, preferences.New(root), calculator.CurrencyOptions{
			Client: client, OnCommit: onCommit, OnChange: onChange, OnOperation: feedback.operation,
			OnError: feedback.backgroundError,
		})
	}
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
