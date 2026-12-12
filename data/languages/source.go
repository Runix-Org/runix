//go:build !generate_assets

// Package languages embeds the generated language catalogs.
package languages

import _ "embed"

//go:embed content.json
var Content []byte

//go:embed translation.json
var Translation []byte
