package product

import (
	"context"
	"fmt"
	"os"
	"time"

	"runix/internal/notes"
	"runix/internal/usage"
)

// startNotesRetention admits one bounded batch at startup and each interval. DATA
// owns background admission; a busy owner defers work rather than delaying users.
func startNotesRetention(store *notes.Store, state *usage.Store) func() {
	if store == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		lastError := ""
		for {
			_, err := store.RunRetention(ctx, state)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if text := err.Error(); text != lastError {
					fmt.Fprintf(os.Stderr, "Could not finish Notes retention: %s\n", text)
					lastError = text
				}
			} else {
				lastError = ""
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
