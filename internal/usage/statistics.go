package usage

import (
	"database/sql"

	"runix/internal/launchable"
)

// Statistics retains a positive count and an optional UTC Unix millisecond timestamp.
// A null LastSuccess means that the launch date is unknown, not the Unix epoch.
type Statistics struct {
	Count       int64
	LastSuccess sql.NullInt64
}

// SuccessEvent captures the identity and UTC Unix milliseconds at the accounting boundary.
type SuccessEvent struct {
	Identity launchable.Identity
	UnixMS   int64
}
