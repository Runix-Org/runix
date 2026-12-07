package main

import (
	"github.com/spf13/cobra"
	"runix/internal/uidebug"
)

func newCommand() *cobra.Command {
	var socket string
	root := &cobra.Command{
		Use:          "ui-probe",
		Short:        "Inspect or control a UI laboratory.",
		Long:         "Send bounded semantic UI debug requests to a laboratory with debugging enabled.",
		SilenceUsage: true, SilenceErrors: true,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	root.PersistentFlags().StringVar(&socket, "socket", "", "Connect to an enabled UI debug socket.")
	_ = root.MarkPersistentFlagRequired("socket")
	root.AddCommand(&cobra.Command{
		Use:     "snapshot",
		Short:   "Read the current semantic UI snapshot.",
		Example: "  ui-probe --socket /tmp/runix-ui.sock snapshot",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return sendRequest(socket, uidebug.Request{Op: "snapshot"})
		},
	})
	action := &cobra.Command{
		Use:   "action TARGET ACTION [TEXT]",
		Short: "Send an action to a registered UI control.",
		Example: "  ui-probe --socket /tmp/runix-ui.sock action search-query replace hello\n" +
			"  ui-probe --socket /tmp/runix-ui.sock action search-query replace \"-new text\"",
		Args: cobra.RangeArgs(2, 3),
		RunE: func(_ *cobra.Command, args []string) error {
			text := ""
			if len(args) == 3 {
				text = args[2]
			}
			return sendRequest(socket, uidebug.Request{Op: "action", Target: args[0], Action: args[1], Text: text})
		},
	}
	// Action text is opaque, including leading dashes and spaces in one argument.
	action.Flags().SetInterspersed(false)
	root.AddCommand(action)
	return root
}
