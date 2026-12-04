// Package traycolor defines the durable tray icon color choice without UI dependencies.
package traycolor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"runix/internal/datadb"
)

// Mode is a persisted tray icon color mode.
type Mode string

const (
	UniversalColored Mode = "universal-colored"
	ColoredDark      Mode = "colored-dark"
	ColoredLight     Mode = "colored-light"
	MonochromeDark   Mode = "monochrome-dark"
	MonochromeLight  Mode = "monochrome-light"
)

// Color returns the icon color for this mode, or an empty string for invalid modes.
func (m Mode) Color() string {
	switch m {
	case UniversalColored:
		return "#168D7D"
	case ColoredDark:
		return "#65D8BF"
	case ColoredLight:
		return "#087F6D"
	case MonochromeDark:
		return "#E6E9EE"
	case MonochromeLight:
		return "#343B46"
	default:
		return ""
	}
}

// Valid reports whether m is a supported mode.
func (m Mode) Valid() bool { return m.Color() != "" }

const Default Mode = ColoredDark

// Store reads and writes the tray color preference in shared DATA.
type Store struct{ data *datadb.Store }

// NewStore borrows the shared DATA owner.
func NewStore(data *datadb.Store) *Store { return &Store{data: data} }

// Load returns the persisted mode or the default when no choice has been saved.
func (s *Store) Load(ctx context.Context) (Mode, error) {
	var mode string
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT mode FROM tray_color_preference WHERE id=1").Scan(&mode)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return "", fmt.Errorf("load tray color preference: %w", err)
	}
	if mode == "" {
		return Default, nil
	}
	choice := Mode(mode)
	if !choice.Valid() {
		return "", fmt.Errorf(
			"saved tray color mode %q is not supported; choose a valid tray color mode in Settings", mode)
	}
	return choice, nil
}

// Save persists a valid mode and publishes it only after DATA commits.
func (s *Store) Save(ctx context.Context, mode Mode) error {
	if !mode.Valid() {
		return fmt.Errorf("invalid tray color mode %q", mode)
	}
	return s.data.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO tray_color_preference(id,mode) VALUES(1,?)
			ON CONFLICT(id) DO UPDATE SET mode=excluded.mode`, string(mode))
		return err
	})
}
