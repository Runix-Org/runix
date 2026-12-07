package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"runix/internal/search"
	"runix/internal/ui/qmlbridge"
)

//go:embed Main.qml
var document []byte

//go:embed ControlsGallery.qml
var controlsGallery []byte

//go:embed DetailSpecimen.qml
var detailSpecimen []byte

type command struct {
	HyprlandWindow   bool
	DebugSocket      string
	ActivationSocket string
	StartHidden      bool
	QtArgs           []string
}

func newCommand() *cobra.Command {
	options := &command{}
	root := &cobra.Command{
		Use:          "ui-lab [flags] -- [Qt arguments...]",
		Short:        "Run the development UI laboratory.",
		Long:         "Run the development UI laboratory. Arguments after -- are passed to Qt.",
		SilenceUsage: true, SilenceErrors: true,
		Example: "  ui-lab -- --help\n" +
			"  ui-lab --activation-socket /tmp/runix-ui.sock -- -platform offscreen",
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			options.QtArgs = args
			return options.Run()
		},
	}
	root.Flags().BoolVar(&options.HyprlandWindow, "hyprland-window", false,
		"Use Hyprland IPC to control window size, position, and focus.")
	root.Flags().StringVar(&options.DebugSocket, "debug-socket", "",
		"Enable the development debug socket at this private path.")
	root.Flags().StringVar(&options.ActivationSocket, "activation-socket", "",
		"Use this private activation path. By default, use a new temporary directory.")
	root.Flags().BoolVar(&options.StartHidden, "start-hidden", false,
		"Start hidden and wait for an activation request.")
	return root
}

func (command *command) Run() error {
	endpoint := command.ActivationSocket
	if endpoint == "" {
		directory, err := os.MkdirTemp("", "runix-activation.")
		if err != nil {
			return fmt.Errorf("create activation directory: %w", err)
		}
		defer func() { _ = os.Remove(directory) }()
		endpoint = filepath.Join(directory, "ui.sock")
	}
	fmt.Printf("Activation socket: %s\n", endpoint)
	iconDirectory, iconRefs, iconErr := iconFixture()
	if iconErr != nil {
		return iconErr
	}
	defer func() { _ = os.RemoveAll(iconDirectory) }()
	args := append([]string{os.Args[0]}, command.QtArgs...)
	options := qmlbridge.Options{
		HyprlandWindow:   command.HyprlandWindow,
		DebugSocket:      command.DebugSocket,
		ActivationSocket: endpoint,
		StartHidden:      command.StartHidden,
		Activate:         func(id string) { fmt.Printf("Activated record: %s\n", id) },
		TableRecords:     tableFixture(),
		IconThemePaths:   []string{iconDirectory},
		IconThemes:       []string{"runix-a", "runix-b"},
		DetailContent:    detailFixture,
		ControlsGallery:  controlsGallery,
		DetailSpecimen:   detailSpecimen,
		DetailLink:       func(url string) { fmt.Printf("Allowed detail link: %s\n", url) },
	}
	index := search.NewIndex(searchFixture(iconRefs), search.DefaultPolicy())
	return qmlbridge.Run(args, document, index.Search, options)
}
