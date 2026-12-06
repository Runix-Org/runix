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
	ID          string                 `json:"id"`
	Action      string                 `json:"action"`
	ProviderID  string                 `json:"provider_id,omitempty"`
	ItemID      string                 `json:"item_id,omitempty"`
	Preferred   *waylandhotkey.Trigger `json:"preferred,omitempty"`
	Enabled     bool                   `json:"enabled"`
	Activation  string                 `json:"activation"`
	RetryReason string                 `json:"retry_reason,omitempty"`
}

func (a Assignment) BindingID() string {
	if a.Action == "toggle" {
		return "runix:toggle"
	}
	return fmt.Sprintf("runix:command:%d:%s:%d:%s", len(a.ProviderID), a.ProviderID, len(a.ItemID), a.ItemID)
}

func (a Assignment) Label() string {
	if a.Preferred == nil {
		return "Unassigned"
	}
	return a.Preferred.Label()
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
	if err := a.ValidateTarget(); err != nil {
		return err
	}
	if a.ID != a.BindingID() {
		return errors.New("hotkey binding ID does not match target")
	}
	if a.Activation != "press" {
		return errors.New("unsupported hotkey activation")
	}
	if a.Preferred != nil {
		if err := a.Preferred.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func permanentCommand(id string) bool {
	switch id {
	case "settings", "create-shortcut", "notifications-history", "translate",
		"notes-search", "notes-create", "notes-open-last":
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
			if a.Enabled && previous.Enabled && a.Preferred != nil && previous.Preferred != nil &&
				*a.Preferred == *previous.Preferred {
				return errors.New("duplicate hotkey trigger")
			}
		}
	}
	return nil
}

type store struct {
	path          string
	write         func(string, []byte) (bool, error)
	writeExpected func(string, []byte, *[32]byte) (bool, error)
}

type migrationError struct {
	committed bool
	err       error
}

func (e *migrationError) Error() string {
	return "Could not migrate shortcut assignments: " + e.err.Error()
}
func (e *migrationError) Unwrap() error { return e.err }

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

func readStoreFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || int(owner.Uid) != os.Getuid() {
		return nil, errors.New("hotkey assignments must be an owner-only 0600 regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return nil, err
	}
	if len(data) > 65536 {
		return nil, errors.New("hotkey assignments exceed 64 KiB")
	}
	return data, nil
}

func (s store) readAll() ([]Assignment, string, error) {
	data, err := readStoreFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "absent", nil
	}
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(data)
	token := hex.EncodeToString(digest[:])
	var header struct {
		Version int `json:"version"`
	}
	if err = json.Unmarshal(data, &header); err != nil {
		return nil, token, fmt.Errorf("read hotkey assignments: %w", err)
	}
	if header.Version == 3 {
		var legacy struct {
			Version     int `json:"version"`
			Assignments []struct {
				Action     string `json:"action"`
				Keysym     uint32 `json:"keysym"`
				Modifiers  uint32 `json:"modifiers"`
				ProviderID string `json:"provider_id,omitempty"`
				ItemID     string `json:"item_id,omitempty"`
			} `json:"assignments"`
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&legacy); err != nil {
			return nil, token, fmt.Errorf("read hotkey assignments: %w", err)
		}
		if err = decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			return nil, token, errors.New("hotkey assignments must contain one JSON object")
		}
		if legacy.Assignments == nil {
			return nil, token, errors.New("unsupported hotkey assignments schema")
		}
		migrated := make([]Assignment, 0, len(legacy.Assignments))
		for _, old := range legacy.Assignments {
			trigger := waylandhotkey.Trigger{
				Kind:     waylandhotkey.TriggerKeyboard,
				Keyboard: waylandhotkey.Combination{Keysym: old.Keysym, Modifiers: old.Modifiers},
			}
			a := Assignment{
				Action: old.Action, ProviderID: old.ProviderID, ItemID: old.ItemID,
				Preferred: &trigger, Enabled: true, Activation: "press",
			}
			a.ID = a.BindingID()
			migrated = append(migrated, a)
		}
		if err = validateAssignments(migrated); err != nil {
			return nil, token, err
		}
		payload, marshalErr := marshalAssignments(migrated)
		if marshalErr != nil {
			return nil, token, marshalErr
		}
		current, readErr := readStoreFile(s.path)
		if readErr != nil {
			return nil, token, readErr
		}
		if sha256.Sum256(current) != digest {
			return nil, token, errors.New("hotkey assignments changed during migration")
		}
		var committed bool
		var writeErr error
		if s.writeExpected != nil {
			committed, writeErr = s.writeExpected(s.path, payload, &digest)
		} else if s.write == nil {
			committed, writeErr = durableWriteExpected(s.path, payload, &digest)
		} else {
			committed, writeErr = s.write(s.path, payload)
			if !committed && writeErr == nil {
				writeErr = errors.New("hotkey migration was not committed")
			}
			if committed || writeErr == nil {
				latest, latestErr := readStoreFile(s.path)
				if latestErr != nil {
					writeErr = latestErr
				} else if sha256.Sum256(latest) != sha256.Sum256(payload) {
					writeErr = errors.New("hotkey assignments changed during migration")
					committed = false
				}
			}
		}
		if !committed {
			latest, latestErr := readStoreFile(s.path)
			if latestErr != nil {
				return nil, token, latestErr
			}
			if sha256.Sum256(latest) != digest {
				return nil, token, errors.New(
					"the shortcut assignment file changed during migration; refresh it before saving",
				)
			}
		}
		if !committed && writeErr == nil {
			writeErr = errors.New("hotkey migration was not committed")
		}
		if committed {
			sum := sha256.Sum256(payload)
			token = hex.EncodeToString(sum[:])
		}
		if writeErr != nil {
			return migrated, token, &migrationError{committed: committed, err: writeErr}
		}
		return migrated, token, nil
	}
	if header.Version != 4 {
		return nil, token, errors.New("unsupported hotkey assignments schema")
	}
	var raw struct {
		Assignments []map[string]json.RawMessage `json:"assignments"`
	}
	if err = json.Unmarshal(data, &raw); err != nil {
		return nil, token, fmt.Errorf("read hotkey assignments: %w", err)
	}
	if raw.Assignments == nil {
		return nil, token, errors.New("unsupported hotkey assignments schema")
	}
	for _, entry := range raw.Assignments {
		for _, required := range []string{"id", "action", "enabled", "activation"} {
			value, ok := entry[required]
			if !ok {
				return nil, token, fmt.Errorf("hotkey assignment is missing %s", required)
			}
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return nil, token, fmt.Errorf("hotkey assignment field %s cannot be null", required)
			}
		}
	}
	var saved document
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&saved); err != nil {
		return nil, token, fmt.Errorf("read hotkey assignments: %w", err)
	}
	if err = decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, token, errors.New("hotkey assignments must contain one JSON object")
	}
	if err = validateAssignments(saved.Assignments); err != nil {
		return nil, token, err
	}
	return saved.Assignments, token, nil
}

func marshalAssignments(assignments []Assignment) ([]byte, error) {
	if assignments == nil {
		assignments = []Assignment{}
	}
	data, err := json.MarshalIndent(document{Version: 4, Assignments: assignments}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (s store) saveAll(assignments []Assignment) (bool, error) {
	if err := validateAssignments(assignments); err != nil {
		return false, err
	}
	data, err := marshalAssignments(assignments)
	if err != nil {
		return false, err
	}
	writer := s.write
	if writer == nil {
		writer = durableWrite
	}
	return writer(s.path, data)
}

// The boolean marks the rename commit point. A directory fsync failure is not a
// pre-commit failure: callers must reconcile the new file, not roll back runtime.
func durableWrite(path string, data []byte) (bool, error) {
	return durableWriteExpected(path, data, nil)
}

func durableWriteExpected(path string, data []byte, expected *[32]byte) (bool, error) {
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
	if expected != nil {
		current, readErr := readStoreFile(path)
		if readErr != nil {
			return false, readErr
		}
		if sha256.Sum256(current) != *expected {
			return false, errors.New("hotkey assignments changed during migration")
		}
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
