// Package hotkeysettings stores native Wayland shortcut intent and coordinates its runtime binding.
package hotkeysettings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"runix/internal/launchable"
	"runix/internal/preferences"
	"runix/internal/waylandhotkey"
)

// Assignment is the saved intent for one toggle or structural catalog target.
type Assignment struct {
	ID         string                 `json:"id"`
	Action     string                 `json:"action"`
	ProviderID string                 `json:"provider_id,omitempty"`
	ItemID     string                 `json:"item_id,omitempty"`
	Preferred  *waylandhotkey.Trigger `json:"preferred,omitempty"`
	Enabled    bool                   `json:"enabled"`
	Activation string                 `json:"activation"`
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
	if a.Action == "command" && (launchable.Identity{ProviderID: a.ProviderID, ItemID: a.ItemID}).Valid() {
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

func sameTarget(a, b Assignment) bool {
	return a.Action == b.Action && a.ProviderID == b.ProviderID && a.ItemID == b.ItemID
}

// AssignmentsKey stores a versionless assignment collection in DATA settings.
// Its format is owned by the DATA schema version, not a nested document version.
const AssignmentsKey = "hotkey_assignments"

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
				a.Preferred.Equal(*previous.Preferred) {
				return errors.New("duplicate hotkey trigger")
			}
		}
	}
	return nil
}

type store struct{ values preferences.Values }

type uncertainSaveError struct{ err error }

func (e *uncertainSaveError) Error() string {
	return "Could not confirm saved shortcut assignments: " + e.err.Error()
}

func (e *uncertainSaveError) Unwrap() error { return e.err }

func assignmentToken(raw json.RawMessage, present bool) string {
	if !present {
		return "absent"
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s store) readAll() ([]Assignment, string, error) {
	values, err := s.values.Read()
	if err != nil {
		return nil, "", err
	}
	raw, present := values[AssignmentsKey]
	token := assignmentToken(raw, present)
	if !present {
		return nil, token, nil
	}
	assignments, err := decodeAssignments(raw)
	return assignments, token, err
}

func decodeAssignments(data []byte) ([]Assignment, error) {
	if len(data) > 65536 {
		return nil, errors.New("hotkey assignments exceed 64 KiB")
	}
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("read hotkey assignments: %w", err)
	}
	if raw == nil {
		return nil, errors.New("hotkey assignments must be a JSON array")
	}
	for _, entry := range raw {
		for _, required := range []string{"id", "action", "enabled", "activation"} {
			value, ok := entry[required]
			if !ok {
				return nil, fmt.Errorf("hotkey assignment is missing %s", required)
			}
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return nil, fmt.Errorf("hotkey assignment field %s cannot be null", required)
			}
		}
	}
	var assignments []Assignment
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&assignments); err != nil {
		return nil, fmt.Errorf("read hotkey assignments: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("hotkey assignments must contain one JSON array")
	}
	if err := validateAssignments(assignments); err != nil {
		return nil, err
	}
	return assignments, nil
}

func marshalAssignments(assignments []Assignment) ([]byte, error) {
	if assignments == nil {
		assignments = []Assignment{}
	}
	return json.Marshal(assignments)
}

// RetireAssignmentTx removes one structural command assignment from the DATA
// settings row inside its caller's transaction. Unrelated assignment intent is
// decoded and preserved; malformed data aborts the caller's transaction.
func RetireAssignmentTx(ctx context.Context, tx *sql.Tx, identity launchable.Identity) error {
	if tx == nil || !identity.Valid() {
		return errors.New("retire shortcut assignment needs a transaction and valid identity")
	}
	var encoded string
	err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", AssignmentsKey).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read DATA hotkey assignments: %w", err)
	}
	assignments, err := decodeAssignments([]byte(encoded))
	if err != nil {
		return fmt.Errorf("read DATA hotkey assignments: %w", err)
	}
	updated := make([]Assignment, 0, len(assignments))
	for _, assignment := range assignments {
		if assignment.Action == "command" && assignment.ProviderID == identity.ProviderID &&
			assignment.ItemID == identity.ItemID {
			continue
		}
		updated = append(updated, assignment)
	}
	if len(updated) == len(assignments) {
		return nil
	}
	data, err := marshalAssignments(updated)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"UPDATE settings SET value=? WHERE key=?", string(data), AssignmentsKey); err != nil {
		return fmt.Errorf("update DATA hotkey assignments: %w", err)
	}
	return nil
}

func (s store) saveAll(assignments []Assignment, expected string) (bool, error) {
	if err := validateAssignments(assignments); err != nil {
		return false, err
	}
	data, err := marshalAssignments(assignments)
	if err != nil {
		return false, err
	}
	if len(data) > 65536 {
		return false, errors.New("hotkey assignments exceed 64 KiB")
	}
	prepared := false
	err = s.values.Update(func(values map[string]json.RawMessage) error {
		raw, present := values[AssignmentsKey]
		if assignmentToken(raw, present) != expected {
			return errors.New("shortcut assignments changed outside runix; refresh before saving")
		}
		if present {
			if _, decodeErr := decodeAssignments(raw); decodeErr != nil {
				return decodeErr
			}
		}
		values[AssignmentsKey] = data
		prepared = true
		return nil
	})
	if err == nil {
		return true, nil
	}
	if !prepared {
		return false, err
	}
	// An error after the callback may be an ambiguous commit. Never replay it.
	// Reconcile the durable value before compensating a native binding.
	current, readErr := s.values.Read()
	if readErr != nil {
		return false, &uncertainSaveError{err: errors.Join(err, readErr)}
	}
	if bytes.Equal(current[AssignmentsKey], data) {
		return true, err
	}
	raw, present := current[AssignmentsKey]
	if assignmentToken(raw, present) != expected {
		return false, &uncertainSaveError{err: err}
	}
	return false, err
}
