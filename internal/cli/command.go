// Package cli owns product command options and startup preparation.
package cli

import (
	"context"
	"errors"
	"os"
	"time"

	"runix/internal/appsettings"
	"runix/internal/commands"
	"runix/internal/desktopintegration"
	"runix/internal/ui/product"

	"github.com/spf13/cobra"
)

// Command configures product commands and instance lifecycle control.
type Command struct {
	debugOptions
	ActivationSocket          string
	StartHidden               bool
	DisableDesktopIntegration bool
}

// NewCommand constructs the product CLI without starting Qt or opening storage.
func NewCommand() *cobra.Command {
	options := &Command{}
	root := &cobra.Command{
		Use: "runix", Short: "Show installed applications with a single runix instance.",
		Long: "Show installed applications with a single runix instance.\n\n" +
			"A cold invocation stays in the foreground. Later calls return after acceptance, not execution.",
		Example: "  runix\n  runix cmd full\n  runix cmd full --page settings",
		Args:    cobra.NoArgs, SilenceUsage: true, SilenceErrors: true,
		RunE: func(_ *cobra.Command, _ []string) error {
			return options.run(commands.Request{Kind: "control", Name: "show"}, true)
		},
	}
	flags := root.PersistentFlags()
	flags.StringVar(&options.ActivationSocket, "activation-socket", "", "Use this private activation socket path.")
	flags.BoolVar(&options.StartHidden, "start-hidden", false,
		"Start a new instance hidden; only valid without a command.")
	flags.BoolVar(&options.DisableDesktopIntegration, "disable-desktop-integration", false,
		"Disable desktop window control and runtime rules for a new instance.")
	root.AddCommand(commands.NewCLI(func(request commands.Request) error { return options.run(request, false) }))
	options.configureDebug(root)
	return root
}

// run forwards to the primary or owns a newly elected product until it quits.
func (command *Command) run(request commands.Request, bare bool) error {
	if command.StartHidden {
		request = commands.Request{Kind: "control", Name: "noop"}
	}
	if command.StartHidden && !bare {
		return errors.New("--start-hidden is only valid without a command")
	}
	operation, err := commands.Resolve(request)
	if err != nil {
		return err
	}
	endpoint := command.ActivationSocket
	if endpoint == "" {
		endpoint, err = defaultEndpoint(os.Stderr)
		if err != nil {
			return err
		}
	}
	options := product.Options{ActivationSocket: endpoint}
	if debugErr := command.applyDebugOptions(&options, bare || request.Kind == "cmd"); debugErr != nil {
		return debugErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	lock, err := route(ctx, endpoint, request)
	cancel()
	if err != nil {
		return err
	}
	if lock == nil {
		if command.hasDebugOption() {
			return errors.New("--debug-socket cannot be forwarded to the existing instance")
		}
		return nil
	}
	defer lock.Close()
	storage, err := appsettings.Open(context.Background(), appsettings.Environment{
		DataHome:  os.Getenv("XDG_DATA_HOME"),
		StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME"),
	})
	if err != nil {
		return err
	}
	defer func() { _ = storage.Close(context.Background()) }()
	options.Storage = storage
	integration, err := desktopintegration.Detect(context.Background(), command.DisableDesktopIntegration)
	if err != nil {
		return err
	}
	if command.StartHidden {
		operation = ""
	}
	options.StartHidden = true
	options.WindowControl = integration.WindowControl
	options.InitialOperation = operation
	restart := newRestartPlan(command, endpoint, storage.Durable)
	options.Scale = restart.scaleOptions()
	options.RestartContentLanguage = func() error { return restart.prepare("general", "content-language") }
	options.RestartFormattingLocale = func() error { return restart.prepare("general", "formatting-locale") }
	if runErr := product.Run([]string{os.Args[0]}, options); runErr != nil {
		return runErr
	}
	if err := storage.Close(context.Background()); err != nil {
		return err
	}
	if restart.requested {
		return restart.execute()
	}
	return nil
}
