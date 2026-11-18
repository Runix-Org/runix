package product

import (
	"context"
	"fmt"
	"os"

	"runix/internal/notifications"
	"runix/internal/usage"
)

// startNotifications runs only after primary election. Storage failures do not disable publication.
func startNotifications() (*notifications.Service, func()) {
	ctx := context.Background()
	store, err := usage.Open(ctx, usage.Environment{
		StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME"),
	})
	var repository notifications.Repository
	if store != nil {
		repository = store
	}
	service := notifications.NewPersistent(repository, err)
	return service, func() {
		if shutdownErr := service.Shutdown(ctx); shutdownErr != nil {
			fmt.Fprintf(os.Stderr, "notification history shutdown failed: %v\n", shutdownErr)
		}
		if store != nil {
			if closeErr := store.Close(ctx); closeErr != nil {
				fmt.Fprintf(os.Stderr, "notification history close failed: %v\n", closeErr)
			}
		}
	}
}
