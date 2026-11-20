package product

import (
	"context"
	"sync"

	"runix/internal/calculator"
	"runix/internal/notifications"
)

// currencyFeedback translates accepted manual operations, never query/card state.
// The service joins callbacks before the notification owner is closed.
type currencyFeedback struct {
	mu         sync.Mutex
	publisher  *notifications.Service
	currency   *calculator.CurrencyService
	runtime    *calculator.Runtime
	operations map[uint64]uint64
	retryID    uint64
}

func currencySettingsAction() []notifications.Action {
	return []notifications.Action{{
		ID: "calculator-settings", Label: "Open Calculator Settings",
		Kind: "settings", Section: "calculator", Enabled: true,
	}}
}

func (f *currencyFeedback) operation(event calculator.CurrencyOperation) {
	f.mu.Lock()
	defer f.mu.Unlock()
	message := notifications.Message{
		Source: "calculator", Severity: notifications.Progress,
		Title: "Updating exchange rates", Actions: currencySettingsAction(),
	}
	id := f.operations[event.ID]
	switch event.Stage {
	case "preparing":
		if f.retryID != 0 {
			f.publisher.UnregisterActionOwner(f.retryID)
			f.retryID = 0
		}
		var accepted bool
		id, accepted = f.publisher.Create(message)
		if !accepted {
			return
		}
		f.operations[event.ID] = id
		f.publisher.RegisterActionOwner(id, []notifications.Action{{
			ID: "cancel-rates", Label: "Cancel Operation", Kind: "cancel", Enabled: true,
		}}, func(action string) bool {
			return action == "cancel-rates" && f.currency.CancelOperation(event.ID)
		})
	case "downloading":
		message.Message = "Downloading exchange rates."
		// Preserve the live Cancel action while downloads remain cancelable.
		message.Actions = nil
		f.publisher.Update(id, message)
	case "applying":
		message.Message = "Applying exchange rates."
		f.publisher.Update(id, message)
	case "finished":
		delete(f.operations, event.ID)
		if id == 0 {
			return
		}
		if event.Shutdown {
			// Leave durable Progress for Interrupted recovery on next startup.
			f.publisher.UnregisterActionOwner(id)
			return
		}
		message.Severity, message.Title = notifications.Success, "Exchange rates updated"
		switch {
		case event.Cancelled:
			message.Severity, message.Title = notifications.Info, "Exchange rate update cancelled"
		case event.Err != nil && event.Committed:
			message.Severity, message.Title = notifications.Warning, "Some exchange rates updated"
			message.Message = "Other rates could not be updated. Previously available rates were kept."
		case event.Err != nil:
			message.Severity, message.Title = notifications.Error, "Could not update exchange rates"
			message.Message = "Previously available rates were kept. Try again or open Calculator Settings."
		}
		// Network errors can contain credentials and URLs. Keep them out of durable rows.
		if event.Err != nil && !event.Cancelled {
			message.SessionDetails = event.Err.Error()
		}
		f.publisher.Complete(id, message)
		if event.Err != nil || event.Cancelled {
			f.retryID = id
			f.publisher.RegisterActionOwner(id, []notifications.Action{{
				ID: "retry-rates", Label: "Retry", Kind: "retry", Enabled: true,
			}}, func(action string) bool { return f.retry(id, action) })
		}
	}
}

func (f *currencyFeedback) retry(id uint64, action string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if action != "retry-rates" || f.retryID != id || f.currency == nil {
		return false
	}
	state := f.currency.State()
	availability := f.runtime.State().Status
	if state.Pending || state.Closed ||
		(availability != calculator.Available && availability != calculator.NotLoaded) {
		return false
	}
	f.retryID = 0
	f.publisher.UnregisterActionOwner(id)
	f.publisher.Dismiss(id)
	go func() { _ = f.currency.Refresh(context.Background()) }()
	return true
}

func (f *currencyFeedback) backgroundError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.retryID != 0 {
		f.publisher.UnregisterActionOwner(f.retryID)
	}
	id, accepted := f.publisher.Create(notifications.Message{
		Source: "calculator", Group: "rates", Severity: notifications.Error,
		Title: "Could not update all exchange rates", SessionDetails: err.Error(),
		Actions: currencySettingsAction(),
	})
	if accepted {
		f.retryID = id
		f.publisher.RegisterActionOwner(id, []notifications.Action{{
			ID: "retry-rates", Label: "Retry", Kind: "retry", Enabled: true,
		}}, func(action string) bool { return f.retry(id, action) })
	}
}
