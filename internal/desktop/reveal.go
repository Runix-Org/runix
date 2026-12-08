package desktop

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

const revealTimeout = 5 * time.Second

// FileRevealer reveals a desktop file in the user's file manager.
// Use it off the GUI thread.
type FileRevealer struct {
	address string
}

// NewFileRevealer captures the session-bus address from environment. It does not
// connect until Reveal is called and never discovers a bus implicitly.
func NewFileRevealer(environment []string) *FileRevealer {
	var address string
	for _, variable := range environment {
		if value, ok := strings.CutPrefix(variable, "DBUS_SESSION_BUS_ADDRESS="); ok {
			address = value
		}
	}
	return &FileRevealer{address: address}
}

// Reveal asks FileManager1 to show the logical local desktop-file path.
func (r *FileRevealer) Reveal(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, revealTimeout)
	defer cancel()
	if !strings.HasSuffix(path, ".desktop") || !strings.HasPrefix(path, "/") {
		return fmt.Errorf("select an absolute .desktop file: invalid path %q", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("cannot access desktop file %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("desktop file %q is not a regular file", path)
	}
	uri := (&url.URL{Scheme: "file", Path: path}).String()
	connection, err := connectSession(ctx, r.address)
	if err != nil {
		return fmt.Errorf("cannot connect to session D-Bus: %w", err)
	}
	defer func() {
		_ = connection.Close()
		_ = connection.socket.Close()
	}()
	stop := context.AfterFunc(ctx, func() { _ = connection.socket.Close() })
	err = connection.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").CallWithContext(
		ctx, "org.freedesktop.FileManager1.ShowItems", 0, []string{uri}, "").Err
	stopped := stop()
	if !stopped || ctx.Err() != nil {
		_ = connection.socket.Close()
		return fmt.Errorf("file manager reveal was canceled: %w", ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("file manager could not reveal %q: %w", path, err)
	}
	return nil
}
