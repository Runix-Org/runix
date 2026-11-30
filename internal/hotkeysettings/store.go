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

// Assignment is the saved intent for one toggle or permanent command target.
type Assignment struct {
	Action string `json:"action"`
	waylandhotkey.Combination
	ProviderID string `json:"provider_id,omitempty"`
	ItemID     string `json:"item_id,omitempty"`
}

func (a Assignment) ValidateTarget() error {
	if a.Action == "toggle" && a.ProviderID == "" && a.ItemID == "" {
		return nil
	}
	if a.Action == "command" && a.ProviderID == "runix" && permanentCommand(a.ItemID) {
		return nil
	}
	return errors.New("unsupported hotkey assignment target")
}

func (a Assignment) Validate() error {
	if err := a.Combination.Validate(); err != nil {
		return err
	}
	return a.ValidateTarget()
}

func permanentCommand(id string) bool {
	switch id {
	case "settings", "create-shortcut", "notifications-history", "translate":
		return true
	}
	return false
}

func sameTarget(a, b Assignment) bool {
	return a.Action == b.Action && a.ProviderID == b.ProviderID && a.ItemID == b.ItemID
}

type document struct {
	Version     int          `json:"version"`
	Assignments []Assignment `json:"assignments"`
}

// Version 2 did not allow command identity fields, even when they were empty.
type legacyDocument struct {
	Version     int `json:"version"`
	Assignments []struct {
		Action string `json:"action"`
		waylandhotkey.Combination
	} `json:"assignments"`
}

func validateAssignments(assignments []Assignment) error {
	if len(assignments) > 32 {
		return errors.New("too many hotkey assignments")
	}
	for i, a := range assignments {
		if err := a.Validate(); err != nil {
			return err
		}
		for _, previous := range assignments[:i] {
			if sameTarget(a, previous) {
				return errors.New("duplicate hotkey target")
			}
			if a.Combination == previous.Combination {
				return errors.New("duplicate hotkey combination")
			}
		}
	}
	return nil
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

func (s store) readAll() ([]Assignment, string, error) {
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
	if saved.Assignments == nil {
		return nil, token, errors.New("unsupported hotkey assignments schema")
	}
	if saved.Version == 2 {
		legacyDecoder := json.NewDecoder(bytes.NewReader(data))
		legacyDecoder.DisallowUnknownFields()
		if err = legacyDecoder.Decode(new(legacyDocument)); err != nil {
			return nil, token, fmt.Errorf("read version 2 hotkey assignments: %w", err)
		}
		if len(saved.Assignments) > 1 {
			return nil, token, errors.New("unsupported hotkey assignments schema")
		}
		if len(saved.Assignments) == 1 && saved.Assignments[0].Action != "toggle" {
			return nil, token, errors.New("unsupported hotkey action")
		}
	} else if saved.Version != 3 {
		return nil, token, errors.New("unsupported hotkey assignments schema")
	}
	if err = validateAssignments(saved.Assignments); err != nil {
		return nil, token, err
	}
	return saved.Assignments, token, nil
}

func (s store) saveAll(assignments []Assignment) (bool, error) {
	if assignments == nil {
		assignments = []Assignment{}
	}
	if err := validateAssignments(assignments); err != nil {
		return false, err
	}
	saved := document{Version: 3, Assignments: assignments}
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
