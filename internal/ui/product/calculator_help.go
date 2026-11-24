package product

import (
	"context"
	"sync"

	"runix/internal/browserpreference"
	"runix/internal/calculatormanual"
	"runix/internal/desktop"
	"runix/internal/notifications"
)

// calculatorHelp owns only help delivery, never calculator/query or launch usage state.
// open is called on the GUI thread; the worker reads only captured browser intent.
type calculatorHelp struct {
	server     calculatormanual.Server
	browsers   *desktop.Browsers
	preference *browserpreference.Preference
	publisher  notifications.Publisher
	mu         sync.Mutex
	pending    bool
	closed     bool
	cancel     context.CancelFunc
	worker     sync.WaitGroup
}

func (h *calculatorHelp) open() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.pending {
		return false
	}
	if h.browsers == nil || h.preference == nil {
		h.failed("Open Browser Settings and choose an available default browser.", nil)
		return false
	}
	request := desktop.URLRequest{
		DefaultBrowserID: h.preference.ID(), Generation: h.browsers.Snapshot().Generation,
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktop.HandoffTimeout)
	h.pending, h.cancel = true, cancel
	h.worker.Add(1)
	go func() {
		defer h.worker.Done()
		defer cancel()
		address, err := h.server.URL()
		if err != nil {
			h.failed("Click Calculator help to try again. Ordinary calculations still work.", err)
		} else {
			request.URL = address
			if _, err = h.browsers.Open(ctx, request); err != nil && ctx.Err() != context.Canceled {
				h.failed("Check Browser Settings, then click Calculator help to try again.", err)
			}
		}
		h.mu.Lock()
		h.pending, h.cancel = false, nil
		h.mu.Unlock()
	}()
	return true
}

func (h *calculatorHelp) failed(message string, err error) {
	if h.publisher == nil {
		return
	}
	details := ""
	if err != nil {
		details = err.Error()
	}
	h.publisher.Create(notifications.Message{
		Source: "calculator", Group: "help", Severity: notifications.Error,
		Title: "Could not open Calculator help", Message: message, SessionDetails: details,
		Actions: []notifications.Action{{
			ID: "open-browser-settings", Label: "Open Browser Settings",
			Kind: "settings", Section: "browser", Enabled: true,
		}},
	})
}

func (h *calculatorHelp) stop() {
	h.mu.Lock()
	h.closed = true
	if h.cancel != nil {
		h.cancel()
	}
	h.mu.Unlock()
	h.worker.Wait()
	_ = h.server.Close()
}
