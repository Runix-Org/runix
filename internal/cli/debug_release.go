//go:build !devtools

package cli

import (
	"github.com/spf13/cobra"
	"runix/internal/ui/product"
)

type debugOptions struct{}

func (*debugOptions) configureDebug(*cobra.Command) {}

func (*Command) hasDebugOption() bool {
	return false
}

func (*Command) applyDebugOptions(*product.Options, bool) error {
	return nil
}

func (*Command) appendDebugRestartArgs(args []string) []string {
	return args
}
