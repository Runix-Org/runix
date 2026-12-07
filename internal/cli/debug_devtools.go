//go:build devtools

package cli

import (
	"errors"
	"path/filepath"

	"github.com/spf13/cobra"
	"runix/internal/commands"

	"runix/internal/ui/product"
)

type debugOptions struct {
	DebugSocket string
}

func (command *Command) configureDebug(root *cobra.Command) {
	root.PersistentFlags().StringVar(&command.DebugSocket, "debug-socket", "",
		"Enable product inspection on this private Unix socket.")
	root.AddCommand(&cobra.Command{
		Use:       "control <show|hide|toggle|quit>",
		Short:     "Control the development instance, starting it if absent.",
		Example:   "  runix control show\n  runix control quit",
		ValidArgs: []string{"show", "hide", "toggle", "quit"},
		Args:      cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE: func(_ *cobra.Command, args []string) error {
			return command.run(commands.Request{Kind: "control", Name: args[0]}, false)
		},
	})
}

func (command *Command) hasDebugOption() bool {
	return command.DebugSocket != ""
}

func (command *Command) applyDebugOptions(options *product.Options, startup bool) error {
	if !command.hasDebugOption() {
		return nil
	}
	if !startup {
		return errors.New("--debug-socket is only valid without a command or with cmd full")
	}
	if !filepath.IsAbs(command.DebugSocket) {
		return errors.New("--debug-socket needs an absolute socket path")
	}
	if filepath.Clean(command.DebugSocket) == filepath.Clean(options.ActivationSocket) {
		return errors.New("debug and activation sockets must use different paths")
	}
	options.DebugSocket = command.DebugSocket
	return nil
}

func (command *Command) appendDebugRestartArgs(args []string) []string {
	if command.DebugSocket != "" {
		return append(args, "--debug-socket", command.DebugSocket)
	}
	return args
}
