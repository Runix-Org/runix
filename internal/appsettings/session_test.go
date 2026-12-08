package appsettings

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/uiscale"
	"runix/internal/usage"
)

type sessionSuite struct {
	suite.Suite
	env Environment
}

func TestSessionSuite(t *testing.T) { suite.Run(t, new(sessionSuite)) }

func (s *sessionSuite) SetupTest() {
	root := s.T().TempDir()
	s.env = Environment{
		DataHome:  filepath.Join(root, "data"),
		StateHome: filepath.Join(root, "state"), Home: root,
	}
}

func (s *sessionSuite) seedData() {
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: s.env.DataHome})
	s.Require().NoError(err)
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(ctx,
			`INSERT INTO shortcuts VALUES('kept',1,'Kept','kept','https://example.test/','','',0)`)
		return writeErr
	}))
	s.Require().NoError(preferences.NewDatabase(data).Update(func(values map[string]json.RawMessage) error {
		values["interface_scale_percent"] = json.RawMessage("150")
		values["hotkey_assignments"] = json.RawMessage(`[{"id":"runix:toggle","action":"toggle",` +
			`"enabled":true,"activation":"press","retry_reason":"cancelled"}]`)
		return nil
	}))
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		_, writeErr := tx.ExecContext(ctx, "PRAGMA user_version=9")
		return writeErr
	}))
	s.Require().NoError(data.Close(ctx))
}

func (s *sessionSuite) TestStartupLoadsSQLSettingsAndPreservesContent() {
	ctx := context.Background()
	s.seedData()
	state, err := usage.Open(ctx, usage.Environment{StateHome: s.env.StateHome})
	s.Require().NoError(err)
	s.Require().NoError(state.SaveWindowGeometry(ctx, usage.WindowGeometry{Width: 700, Height: 500}))
	s.Require().NoError(preferences.NewDatabase(state).Update(func(values map[string]json.RawMessage) error {
		values["currency_update_metadata"] = json.RawMessage(`{"sources":{}}`)
		return nil
	}))
	s.Require().NoError(state.Close(ctx))
	storage, err := Open(ctx, s.env)
	s.Require().NoError(err)
	s.Require().NoError(storage.SettingsError)
	s.Require().NoError(storage.PreferenceError)
	percent, saved, err := uiscale.Load(storage.Durable)
	s.Require().NoError(err)
	s.True(saved)
	s.Equal(150, percent)
	geometry, err := storage.State.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Require().NotNil(geometry)
	s.Equal(700, geometry.Width)
	metadata, err := storage.Operational.Read()
	s.Require().NoError(err)
	s.JSONEq(`{"sources":{}}`, string(metadata["currency_update_metadata"]))
	s.Require().NoError(storage.Data.Read(ctx, func(tx *sql.Tx) error {
		var name string
		readErr := tx.QueryRowContext(ctx, "SELECT name FROM shortcuts WHERE id='kept'").Scan(&name)
		if readErr != nil {
			return readErr
		}
		s.Equal("Kept", name)
		return nil
	}))
	s.Require().NoError(storage.Close(ctx))
	fresh, err := Open(ctx, s.env)
	s.Require().NoError(err)
	defer func() { s.NoError(fresh.Close(ctx)) }()
	percent, saved, err = uiscale.Load(fresh.Durable)
	s.Require().NoError(err)
	s.True(saved)
	s.Equal(150, percent)
	settings, err := fresh.Durable.Read()
	s.Require().NoError(err)
	s.JSONEq(`[{"id":"runix:toggle","action":"toggle","enabled":true,`+
		`"activation":"press"}]`, string(settings["hotkey_assignments"]))
}

func (s *sessionSuite) TestUnavailableStateRetainsDataAndRecovers() {
	ctx := context.Background()
	s.seedData()
	statePath := filepath.Join(s.env.StateHome, "runix", "db.sqlite")
	s.Require().NoError(os.MkdirAll(statePath, 0o700))
	storage, err := Open(ctx, s.env)
	s.Require().NoError(err)
	s.Error(storage.SettingsError)
	percent, saved, err := uiscale.Load(storage.Durable)
	s.Require().NoError(err)
	s.True(saved)
	s.Equal(150, percent)
	_, err = storage.Operational.Read()
	s.Error(err)
	s.Require().NoError(uiscale.Save(storage.Durable, 175))
	s.Require().NoError(storage.Close(ctx))
	s.Require().NoError(os.Remove(statePath))
	recovered, err := Open(ctx, s.env)
	s.Require().NoError(err)
	defer func() { s.NoError(recovered.Close(ctx)) }()
	s.NoError(recovered.SettingsError)
	percent, _, err = uiscale.Load(recovered.Durable)
	s.Require().NoError(err)
	s.Equal(175, percent)
	metadata, err := recovered.Operational.Read()
	s.Require().NoError(err)
	s.NotContains(metadata, "currency_update_metadata")
}
