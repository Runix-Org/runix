// Package commands defines and validates the public command protocol.
package commands

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"runix/internal/settingsnavigation"
)

// Request is one local CLI request.
type Request struct {
	Kind string   `json:"kind"`
	Name string   `json:"name"`
	Args []string `json:"args,omitempty"`
}

// NewCLI constructs the registered product commands for both build variants.
func NewCLI(run func(Request) error) *cobra.Command {
	command := &cobra.Command{
		Use: "cmd", Short: "Run a registered command.",
		Example: "  runix cmd full\n  runix cmd full --page settings",
		Args:    cobra.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	var full FullCommand
	child := &cobra.Command{
		Use: "full", Short: "Toggle the launcher, or show Settings with --page settings.",
		Example: "  runix cmd full\n  runix cmd full --page settings --section appearance\n" +
			"  runix cmd full --page settings --anchor content-language",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := full.Validate(); err != nil {
				return err
			}
			return run(full.Request())
		},
	}
	child.Flags().AddFlagSet(full.flags())
	command.AddCommand(child)
	return command
}

// FullCommand accepts optional settings navigation.
type FullCommand struct {
	Page    string
	Section string
	Anchor  string
}

// Validate is shared by CLI and wire-option parsing.
func (command FullCommand) Validate() error {
	if command.Page != "" && command.Page != "settings" {
		return fmt.Errorf("unknown page %q; use settings", command.Page)
	}
	if command.Section != "" && command.Section != "appearance" && command.Section != "shortcut" {
		return fmt.Errorf("unknown settings section %q; use appearance or shortcut", command.Section)
	}
	if command.Section != "" && command.Page != "settings" {
		return errors.New("--section requires --page settings")
	}
	if command.Anchor != "" {
		if command.Page != "settings" {
			return errors.New("--anchor requires --page settings")
		}
		_, err := settingsnavigation.Resolve(command.settingsRoute())
		return err
	}
	return nil
}

// Request creates the protocol request for the full command.
func (command FullCommand) Request() Request {
	request := Request{Kind: "cmd", Name: "full"}
	if command.Page != "" {
		request.Args = append(request.Args, "--page", command.Page)
	}
	if command.Section != "" {
		request.Args = append(request.Args, "--section", command.Section)
	}
	if command.Anchor != "" {
		request.Args = append(request.Args, "--anchor", command.Anchor)
	}
	return request
}

func (command FullCommand) settingsRoute() settingsnavigation.Route {
	page := settingsnavigation.General
	if command.Section != "" {
		page = settingsnavigation.Page(command.Section)
	}
	return settingsnavigation.Route{Page: page, Anchor: command.Anchor}
}

func (command *FullCommand) flags() *pflag.FlagSet {
	flags := pflag.NewFlagSet("full", pflag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&command.Page, "page", "", "Show Settings with --page settings.")
	flags.StringVar(&command.Section, "section", "", "Select appearance or shortcut; requires --page settings.")
	flags.StringVar(&command.Anchor, "anchor", "", "Reveal a setting by its stable ID; requires --page settings.")
	return flags
}

func parseFullArgs(args []string) (FullCommand, error) {
	var command FullCommand
	flags := command.flags()
	if err := flags.Parse(args); err != nil {
		return command, err
	}
	if flags.NArg() != 0 {
		return command, errors.New("full does not accept positional arguments")
	}
	return command, command.Validate()
}

// Resolve validates a protocol request and returns the corresponding UI action.
func Resolve(request Request) (string, error) {
	switch request.Kind {
	case "control":
		return validateControl(request)
	case "cmd":
		if request.Name != "full" {
			return "", fmt.Errorf("unknown command %q", request.Name)
		}
		if len(request.Args) == 0 {
			return "toggle", nil
		}
		command, err := parseFullArgs(request.Args)
		if err != nil {
			return "", err
		}
		if command.Page != "settings" {
			return "toggle", nil
		}
		resolved, err := settingsnavigation.Resolve(command.settingsRoute())
		if err != nil {
			return "", err
		}
		if resolved.Anchor != "" {
			return "settings:" + string(resolved.Page) + "#" + resolved.Anchor, nil
		}
		if resolved.Page == settingsnavigation.General {
			return "settings", nil
		}
		return "settings:" + string(resolved.Page), nil
	default:
		return "", fmt.Errorf("unknown request kind %q", request.Kind)
	}
}

func validateControl(request Request) (string, error) {
	if len(request.Args) != 0 {
		return "", errors.New("control action does not accept arguments")
	}
	switch request.Name {
	case "show", "hide", "toggle", "quit", "noop":
		return request.Name, nil
	default:
		return "", errors.New("control action must be show, hide, toggle, quit, or noop")
	}
}
