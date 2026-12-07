package product

import (
	"context"
	"sync"

	"runix/internal/browserpreference"
	"runix/internal/desktop"
	"runix/internal/notifications"
)

type helpServer interface {
	URL() (string, error)
	Close() error
}

// manualHelp owns help delivery through the committed browser route.
type manualHelp struct {
	server          helpServer
	browsers        *desktop.Browsers
	preference      *browserpreference.Preference
	publisher       notifications.Publisher
	topic           string
	source          string
	retryMessage    string
	settingsMessage string
	mu              sync.Mutex
	pending         bool
	closed          bool
	cancel          context.CancelFunc
	worker          sync.WaitGroup
}

func (h *manualHelp) open() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.pending {
		return false
	}
	if h.browsers == nil || h.preference == nil || h.server == nil {
		h.failed("Open General Settings and choose an available default browser.", nil)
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
			message := h.retryMessage
			if message == "" {
				message = "Click Calculator help to try again. Ordinary calculations still work."
			}
			h.failed(message, err)
		} else {
			request.URL = address
			if _, err = h.browsers.Open(ctx, request); err != nil && ctx.Err() != context.Canceled {
				message := h.settingsMessage
				if message == "" {
					message = "Check Default browser in General Settings, then click Calculator help to try again."
				}
				h.failed(message, err)
			}
		}
		h.mu.Lock()
		h.pending, h.cancel = false, nil
		h.mu.Unlock()
	}()
	return true
}

func (h *manualHelp) failed(message string, err error) {
	if h.publisher == nil {
		return
	}
	details := ""
	if err != nil {
		details = err.Error()
	}
	source, topic := h.source, h.topic
	if source == "" {
		source = "calculator"
	}
	if topic == "" {
		topic = "Calculator"
	}
	h.publisher.Create(notifications.Message{
		Source: source, Group: "help", Severity: notifications.Error,
		Title: "Could not open " + topic + " help", Message: message, SessionDetails: details,
		Actions: []notifications.Action{{
			ID: "open-browser-settings", Label: "Open General Settings",
			Kind: "settings", Section: "general#default-browser", Enabled: true,
		}},
	})
}

func (h *manualHelp) stop() {
	h.mu.Lock()
	h.closed = true
	if h.cancel != nil {
		h.cancel()
	}
	h.mu.Unlock()
	h.worker.Wait()
	if h.server != nil {
		_ = h.server.Close()
	}
}
