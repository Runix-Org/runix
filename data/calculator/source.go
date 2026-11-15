// Package calculator embeds the generated project-owned native calculator bridge.
package calculator

import _ "embed"

// Source contains the native bridge prepared by just native-payload.
//
//go:embed calculator.so
var Source []byte
