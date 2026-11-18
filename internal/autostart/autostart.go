// Package autostart manages runix's explicitly-owned XDG autostart entry.
package autostart

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// Snapshot describes the durable autostart setting.
type Snapshot struct {
	Enabled bool   `json:"enabled"`
	Path    string `json:"path"`
	Error   string `json:"error,omitempty"`
}

// Manager owns exactly one entry, identified by its complete expected contents.
type Manager struct {
	path string
	data []byte
}

// New creates a manager for the absolute product executable.
func New(executable string) (*Manager, error) {
	if !filepath.IsAbs(executable) {
		return nil, errors.New("autostart executable path must be absolute")
	}
	if !utf8.ValidString(executable) {
		return nil, errors.New("autostart executable path is not valid UTF-8")
	}
	for _, r := range executable {
		if unicode.IsControl(r) {
			return nil, errors.New("autostart executable path contains an unsupported control character")
		}
	}
	root := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root = filepath.Join(home, ".config")
	}
	escaper := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "$", `\\$`, "`", "\\\\`", "%", "%%")
	quoted := `"` + escaper.Replace(executable) + `"`
	data := []byte("[Desktop Entry]\nType=Application\nName=Runix\nExec=" + quoted +
		" --start-hidden\nX-GNOME-Autostart-enabled=true\n")
	return &Manager{path: filepath.Join(root, "autostart", "runix.desktop"), data: data}, nil
}

// Read reports enabled only when the file is the exact entry this manager writes.
func (m *Manager) Read() (Snapshot, error) {
	s := Snapshot{Path: m.path}
	if err := ensureAutostartDir(filepath.Dir(m.path)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return withError(s, err)
	}
	_, err := managedIdentity(m.path, m.data)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return withError(s, err)
	}
	s.Enabled = true
	return s, nil
}

// Set atomically enables, or removes only an exact managed entry.
func (m *Manager) Set(enabled bool) (Snapshot, error) {
	s, err := m.Read()
	if err != nil {
		return s, err
	}
	if enabled {
		if s.Enabled {
			return s, nil
		}
		if mkdirErr := os.MkdirAll(filepath.Dir(m.path), 0o700); mkdirErr != nil {
			return withError(s, mkdirErr)
		}
		if directoryErr := ensureAutostartDir(filepath.Dir(m.path)); directoryErr != nil {
			return withError(s, directoryErr)
		}
		if writeErr := writeAtomic(m.path, m.data); writeErr != nil {
			if actual, readErr := m.Read(); readErr == nil {
				s.Enabled = actual.Enabled
			}
			return withError(s, writeErr)
		}
		s.Enabled = true
		return s, nil
	}
	if !s.Enabled {
		return s, nil
	}
	if directoryErr := ensureAutostartDir(filepath.Dir(m.path)); directoryErr != nil {
		return withError(s, directoryErr)
	}
	identity, err := managedIdentity(m.path, m.data)
	if err != nil {
		return withError(s, err)
	}
	current, err := os.Lstat(m.path)
	if err != nil {
		return withError(s, err)
	}
	if !os.SameFile(identity, current) {
		return withError(s, fmt.Errorf("refusing to remove changed autostart entry: %s", m.path))
	}
	if removeErr := os.Remove(m.path); removeErr != nil {
		return withError(s, removeErr)
	}
	s.Enabled = false
	dir, err := os.Open(filepath.Dir(m.path))
	if err != nil {
		return withError(s, err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return withError(s, err)
	}
	return s, nil
}

func withError(s Snapshot, err error) (Snapshot, error) {
	s.Error = err.Error()
	return s, err
}

func managedIdentity(path string, expected []byte) (os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > int64(len(expected)) {
		return nil, fmt.Errorf("autostart entry is not a private runix-managed file: %s", path)
	}
	if !ownedByCurrentUser(info) {
		return nil, fmt.Errorf("autostart entry is not owned by the current user: %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(expected)+1)))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(data, expected) {
		return nil, fmt.Errorf("refusing to claim user-modified autostart entry: %s", path)
	}
	current, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, current) {
		return nil, fmt.Errorf("autostart entry changed while being read: %s", path)
	}
	return info, nil
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".runix-autostart-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	// Link prevents replacement of an entry created concurrently after Read.
	if err = os.Link(name, path); err != nil {
		return err
	}
	if err = os.Remove(name); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func ensureAutostartDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("autostart directory is unavailable at %s: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("autostart destination is not a real directory; inspect %s", path)
	}
	if !ownedByCurrentUser(info) {
		return fmt.Errorf("autostart directory is not owned by the current user; inspect %s", path)
	}
	return nil
}

func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid()
}
