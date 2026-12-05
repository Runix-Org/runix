// Package cli owns product command options and startup preparation.
package cli

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"runix/internal/appsettings"
	"runix/internal/commands"
	"runix/internal/desktopintegration"
	"runix/internal/ui/product"

	"github.com/alecthomas/kong"
)

// Command configures product commands and instance lifecycle control.
type Command struct {
	commands.CLI
	debugOptions
	ActivationSocket          string   `help:"Use this private activation socket path." placeholder:"PATH"`
	StartHidden               bool     `help:"Start a new instance hidden; only valid without a command."`
	DisableDesktopIntegration bool     `help:"Disable desktop window control and runtime rules for a new instance."`
	Launch                    struct{} `cmd:"" default:"withargs" hidden:""`
	Control                   struct {
		Operation string `arg:"" enum:"show,hide,toggle,quit" help:"Change visibility or quit the instance."`
	} `cmd:"" help:"Control the instance, starting it if absent. Example: runix control quit."`
}

// Run forwards to the existing primary or owns a newly elected product until it quits.
func (command *Command) Run(parsed *kong.Context) error {
	request := commands.Request{Kind: "control", Name: "show"}
	bare := parsed.Command() == "launch"
	if strings.HasPrefix(parsed.Command(), "cmd ") {
		request = command.Request()
	} else if !bare {
		request.Name = command.Control.Operation
	}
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
