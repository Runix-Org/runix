package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"runix/internal/localipc"
)

func defaultEndpoint(stderr io.Writer) (string, error) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	directory := filepath.Join(runtimeDir, "runix")
	if _, err := localipc.CheckPrivateDirectory(runtimeDir); err != nil {
		directory = filepath.Join(os.TempDir(), fmt.Sprintf("runix-%d", os.Getuid()))
		fmt.Fprintf(stderr, "Using fallback activation socket: %s\n", filepath.Join(directory, "activation.sock"))
	}
	// #nosec G703 -- The selected directory is checked for ownership, permissions, and final symlinks below.
	if err := os.Mkdir(directory, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("create activation directory: %w", err)
	}
	if _, err := localipc.CheckPrivateDirectory(directory); err != nil {
		return "", errors.New("activation directory must be a private directory owned by this user")
	}
	return filepath.Join(directory, "activation.sock"), nil
}
