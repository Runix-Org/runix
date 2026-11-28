// Package themes embeds upstream and runix themes with upstream provenance.
package themes

import "embed"

// Source contains upstream and local themes, the source manifest and the upstream license.
//
//go:embed bundled local
var Source embed.FS
