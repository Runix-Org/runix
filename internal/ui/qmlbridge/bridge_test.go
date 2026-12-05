package qmlbridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/uitest"

	"github.com/stretchr/testify/suite"
)

type StartupSuite struct{ suite.Suite }

func TestStartupSuite(t *testing.T) { suite.Run(t, new(StartupSuite)) }

func (s *StartupSuite) TestExistingActivationPathReturnsErrorWithoutPanic() {
	s.T().Setenv("QT_QPA_PLATFORM", "offscreen")
	env, _, data := uitest.AppearanceFixture(s.T())
	s.Require().NoError(preferences.NewDatabase(data).Update(func(values map[string]json.RawMessage) error {
		values["private"] = json.RawMessage(`true`)
		return nil
	}))
	s.Require().NoError(data.Close(context.Background()))
	s.T().Setenv("XDG_CONFIG_HOME", filepath.Join(env.Home, "config"))
	s.T().Setenv("XDG_DATA_HOME", env.DataHome)
	s.T().Setenv("XDG_STATE_HOME", env.StateHome)
	s.T().Setenv("HOME", env.Home)
	directory := filepath.Join(env.Home, "endpoint")
	s.Require().NoError(os.Mkdir(directory, 0o700))
	path := filepath.Join(directory, "activation.sock")
	marker := []byte("existing endpoint")
	s.Require().NoError(os.WriteFile(path, marker, 0o600))
	err := Run([]string{"startup-regression"}, []byte("import QtQuick\nWindow { visible: false }"), nil,
		Options{ActivationSocket: path})
	s.Require().ErrorContains(err, "already exists")
	actual, readErr := os.ReadFile(path)
	s.Require().NoError(readErr)
	s.Equal(marker, actual)
	reopened, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.DataHome, Home: env.Home})
	s.Require().NoError(err)
	defer func() { s.NoError(reopened.Close(context.Background())) }()
	values, readErr := preferences.NewDatabase(reopened).Read()
	s.Require().NoError(readErr)
	s.Contains(values, "private")
}
