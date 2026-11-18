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
	runtime *calculator.Runtime, client *http.Client, publisher notifications.Publisher,
	onCommit func(uint64), onChange func(),
) *calculator.CurrencyService {
	root, err := os.UserConfigDir()
	var service *calculator.CurrencyService
	if err == nil {
		service, err = calculator.NewCurrencyService(runtime, preferences.New(root), calculator.CurrencyOptions{
			Client: client, OnCommit: onCommit, OnChange: onChange,
			OnError: func(err error) {
				publisher.Create(notifications.Message{
					Source: "calculator", Group: "rates", Severity: notifications.Error,
					Title: "Could not update all exchange rates", SessionDetails: err.Error(),
				})
			},
		})
	}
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
