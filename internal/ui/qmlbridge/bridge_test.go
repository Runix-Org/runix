package qmlbridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"runix/internal/preferences"
	"runix/internal/uitest"

	"github.com/stretchr/testify/suite"
)

type StartupSuite struct{ suite.Suite }

func TestStartupSuite(t *testing.T) { suite.Run(t, new(StartupSuite)) }

func (s *StartupSuite) TestExistingActivationPathReturnsErrorWithoutPanic() {
	s.T().Setenv("QT_QPA_PLATFORM", "offscreen")
	env, _, data := uitest.AppearanceFixture(s.T())
	s.Require().NoError(data.Close(context.Background()))
	s.T().Setenv("XDG_CONFIG_HOME", env.ConfigHome)
	s.T().Setenv("XDG_DATA_HOME", env.DataHome)
	s.T().Setenv("XDG_STATE_HOME", env.StateHome)
	s.T().Setenv("HOME", env.Home)
	directory := filepath.Join(env.Home, "endpoint")
	s.Require().NoError(os.Mkdir(directory, 0o700))
	path := filepath.Join(directory, "activation.sock")
	marker := []byte("existing endpoint")
	s.Require().NoError(os.WriteFile(path, marker, 0o600))
	s.Require().NoError(preferences.New(env.ConfigHome).Update(func(values map[string]json.RawMessage) error {
		values["private"] = json.RawMessage(`true`)
		return nil
	}))
	err := Run([]string{"startup-regression"}, []byte("import QtQuick\nWindow { visible: false }"), nil,
		Options{ActivationSocket: path})
	s.Require().ErrorContains(err, "already exists")
	actual, readErr := os.ReadFile(path)
	s.Require().NoError(readErr)
	s.Equal(marker, actual)
	config, readErr := os.ReadFile(filepath.Join(env.ConfigHome, "runix", "config.json"))
	s.Require().NoError(readErr)
	var values map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(config, &values))
	s.Contains(values, "private")
}
