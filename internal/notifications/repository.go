package notifications

import (
	"context"
	"time"
)

// Repository stores only safe projections. Implementations own schema and operation ownership.
// Reserve returns the base of an exclusive block of 2^32 IDs before publication starts.
// LoadNotifications recovers abandoned operations and applies retention without touching live owners.
// Apply is atomic; deletions and clear precede upserts within a mutation.
// Implementations must honor context cancellation and return within the existing two-second
// storage operation ceiling. Shutdown relies on this bound to join before the repository closes.
type Repository interface {
	Reserve(context.Context) (uint64, error)
	LoadNotifications(context.Context, Retention) ([]PersistentEntry, error)
	Apply(context.Context, Mutation, Retention) error
}

type Retention struct {
	Now   time.Time
	Age   time.Duration
	Limit int
}

type Mutation struct {
	Upserts []PersistentEntry
	Delete  []uint64
	Clear   bool
}
