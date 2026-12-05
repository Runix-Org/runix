// Package appsettings coordinates primary-only storage before Qt reads settings.
package appsettings

import (
	"context"
	"database/sql"
	"errors"

	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/usage"
)

// Environment captures paths without changing process environment.
type Environment struct{ DataHome, StateHome, Home string }

// Session owns DATA and the STATE connection borrowed by currency metadata.
// All consumers must stop before Close.
type Session struct {
	Data            *datadb.Store
	State           *usage.Store
	Durable         *preferences.Database
	Operational     *preferences.Database
	Preferences     *usage.PreferenceStore
	PreferenceError error
	SettingsError   error
}

func Open(ctx context.Context, env Environment) (*Session, error) {
	s := &Session{}
	var err error
	s.Data, err = datadb.Open(ctx, datadb.Environment{DataHome: env.DataHome, Home: env.Home})
	if err != nil {
		return nil, err
	}
	stateEnv := usage.Environment{StateHome: env.StateHome, Home: env.Home}
	s.Preferences, s.PreferenceError = usage.OpenPreferences(ctx, s.Data)
	s.State, err = usage.Open(ctx, stateEnv)
	stateErr := err
	s.Durable = preferences.NewDatabase(s.Data)
	if stateErr == nil {
		s.Operational = preferences.NewDatabase(s.State)
	} else {
		s.Operational = preferences.NewDatabase(unavailableState{err: stateErr})
	}
	s.SettingsError = stateErr
	return s, nil
}

func (s *Session) Close(ctx context.Context) error {
	var stateErr, dataErr error
	if s.State != nil {
		stateErr = s.State.Close(ctx)
	}
	if s.Data != nil {
		dataErr = s.Data.Close(ctx)
	}
	return errors.Join(stateErr, dataErr)
}

type unavailableState struct{ err error }

func (s unavailableState) Read(context.Context, func(*sql.Tx) error) error { return s.err }

func (s unavailableState) Write(context.Context, func(*sql.Tx) error) error { return s.err }
