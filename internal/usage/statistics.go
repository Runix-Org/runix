package usage

import (
	"database/sql"

	"runix/internal/frecency"
	"runix/internal/launchable"
)

// Statistics retains usage count, optional UTC timestamp and decayed frecency.
// A null LastSuccess means that the launch date is unknown, not the Unix epoch.
type Statistics struct {
	Count       int64
	LastSuccess sql.NullInt64
	Frecency    frecency.Value
}

// SuccessEvent captures the identity and UTC Unix milliseconds at the accounting boundary.
type SuccessEvent struct {
	Identity    launchable.Identity
	UnixMS      int64
	SkipRanking bool
	revision    uint64
}
