// Package hotkeysettings stores native Wayland shortcut intent and coordinates its runtime binding.
package hotkeysettings

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"runix/internal/waylandhotkey"
)

// Assignment is the saved intent for the single toggle action.
type Assignment struct {
	Action string `json:"action"`
	waylandhotkey.Combination
}

type document struct {
	Version     int          `json:"version"`
	Assignments []Assignment `json:"assignments"`
}

type store struct {
	path  string
	write func(string, []byte) (bool, error)
}

func configPath() (string, error) {
	root := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".config")
	}
	return filepath.Join(root, "runix", "hotkeys.json"), nil
}

func (s store) read() (*Assignment, string, error) {
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "absent", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, "", err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || int(owner.Uid) != os.Getuid() {
		return nil, "", errors.New("hotkey assignments must be an owner-only 0600 regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return nil, "", err
	}
	if len(data) > 65536 {
		return nil, "", errors.New("hotkey assignments exceed 64 KiB")
	}
	digest := sha256.Sum256(data)
	token := hex.EncodeToString(digest[:])
	var saved document
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&saved); err != nil {
		return nil, token, fmt.Errorf("read hotkey assignments: %w", err)
	}
	if err = decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, token, errors.New("hotkey assignments must contain one JSON object")
	}
	if saved.Version != 2 || saved.Assignments == nil || len(saved.Assignments) > 1 {
		return nil, token, errors.New("unsupported hotkey assignments schema")
	}
	if len(saved.Assignments) == 0 {
		return nil, token, nil
	}
	assignment := saved.Assignments[0]
	if assignment.Action != "toggle" {
		return nil, token, errors.New("unsupported hotkey action")
	}
	if err = assignment.Validate(); err != nil {
		return nil, token, err
	}
	return &assignment, token, nil
}

func (s store) save(assignment *Assignment) (bool, error) {
	saved := document{Version: 2, Assignments: []Assignment{}}
	if assignment != nil {
		saved.Assignments = append(saved.Assignments, *assignment)
	}
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return false, err
	}
	return s.write(s.path, append(data, '\n'))
}

// The boolean marks the rename commit point. A directory fsync failure is not a
// pre-commit failure: callers must reconcile the new file, not roll back runtime.
func durableWrite(path string, data []byte) (bool, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return false, err
	}
	dirOwner, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 || int(dirOwner.Uid) != os.Getuid() {
		return false, errors.New("hotkey directory must be a user-owned directory, not a symlink")
	}
	if info, statErr := os.Lstat(path); statErr == nil {
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || int(owner.Uid) != os.Getuid() {
			return false, errors.New("hotkey assignments must be an owner-only 0600 regular file")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return false, statErr
	}
	f, err := os.CreateTemp(dir, ".hotkeys-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return false, err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return true, err
	}
	defer directory.Close()
	return true, directory.Sync()
}
