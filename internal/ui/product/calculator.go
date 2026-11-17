package product

import (
	"fmt"
	"os"

	"runix/internal/calculator"
	"runix/internal/notifications"
	"runix/internal/preferences"
)

// startCurrencyService keeps enabled updates alive while the window is hidden.
// Default-Off construction does not probe the optional calculator runtime.
func startCurrencyService(
	runtime *calculator.Runtime, publisher notifications.Publisher, onCommit func(uint64), onChange func(),
) *calculator.CurrencyService {
	root, err := os.UserConfigDir()
	var service *calculator.CurrencyService
	if err == nil {
		service, err = calculator.NewCurrencyService(runtime, preferences.New(root), calculator.CurrencyOptions{
			OnCommit: onCommit, OnChange: onChange,
		})
	}
	if err != nil {
		const summary = "Could not load currency update settings"
		fmt.Fprintf(os.Stderr, "%s: %v\n", summary, err)
		publisher.Publish(notifications.Message{
			Severity: notifications.Error, Summary: summary, Details: err.Error(), Key: "settings:currency",
		})
	}
	return service
}
