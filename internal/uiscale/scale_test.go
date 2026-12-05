package uiscale

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/preferences"
)

type scaleSuite struct{ suite.Suite }

func TestScaleSuite(t *testing.T) { suite.Run(t, new(scaleSuite)) }

func (s *scaleSuite) TestSaveReopenPreservesOtherOwners() {
	root := s.T().TempDir()
	original := json.RawMessage(`{"mode":"dark","future":{"enabled":true}}`)
	s.Require().NoError(s.sqlPreferences(root).Update(func(values map[string]json.RawMessage) error {
		values["appearance"] = original
		values["shortcut_onboarding_dismissed"] = json.RawMessage("true")
		return nil
	}))
	values := s.sqlPreferences(root)
	s.Require().NoError(Save(values, 125))
	percent, saved, err := Load(values)
	s.Require().NoError(err)
	s.Equal(125, percent)
	s.True(saved)
	settings, err := values.Read()
	s.Require().NoError(err)
	s.JSONEq(string(original), string(settings["appearance"]))
	s.Equal("true", string(settings["shortcut_onboarding_dismissed"]))
}

func (s *scaleSuite) TestInvalidChoiceDoesNotChangeSavedScale() {
	root := s.T().TempDir()
	values := s.sqlPreferences(root)
	s.Require().NoError(Save(values, 125))
	for _, invalid := range []int{0, 70, 76, 201, 205} {
		s.Error(Save(values, invalid))
	}
	percent, saved, err := Load(values)
	s.Require().NoError(err)
	s.Equal(125, percent)
	s.True(saved)
}

func (s *scaleSuite) TestInvalidStoredDataIsNotReplaced() {
	for _, original := range []string{`null`, `"125"`, `126`, `125.5`, `250`} {
		s.Run(original, func() {
			values := s.sqlPreferences(s.T().TempDir())
			s.Require().NoError(values.Update(func(settings map[string]json.RawMessage) error {
				settings[preferenceKey] = json.RawMessage(original)
				return nil
			}))
			_, _, err := Load(values)
			s.Error(err)
			s.Error(Save(values, 150))
			settings, err := values.Read()
			s.Require().NoError(err)
			s.Equal(original, string(settings[preferenceKey]))
		})
	}
}

func (s *scaleSuite) sqlPreferences(root string) *preferences.Database {
	s.T().Helper()
	data, err := datadb.Open(s.T().Context(), datadb.Environment{DataHome: root})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	return preferences.NewDatabase(data)
}
