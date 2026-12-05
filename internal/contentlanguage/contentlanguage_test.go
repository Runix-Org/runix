package contentlanguage

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type contentLanguageSuite struct{ suite.Suite }

func TestContentLanguageSuite(t *testing.T) { suite.Run(t, new(contentLanguageSuite)) }

func (s *contentLanguageSuite) TestAbsentPreferenceDefaultsWithoutWritingFreshOrExistingConfig() {
	for _, existing := range []bool{false, true} {
		root := s.T().TempDir()
		values := testPreferences(s.T(), root)
		if existing {
			s.Require().NoError(values.Update(func(settings map[string]json.RawMessage) error {
				settings["other"] = json.RawMessage(`true`)
				return nil
			}))
		}
		controller := New(values)
		s.Equal(Default, controller.Snapshot().Committed)
		s.NoError(controller.Save(Default))
		settings, err := values.Read()
		s.Require().NoError(err)
		if existing {
			s.Equal(`true`, string(settings["other"]))
		} else {
			s.Empty(settings)
		}
	}
}

func (s *contentLanguageSuite) TestCatalogPinnedDeduplicatedAndSearchable() {
	choices := Choices()
	s.Require().Greater(len(choices), 3)
	s.Equal([]string{"system", "en", "ru"}, []string{choices[0].Code, choices[1].Code, choices[2].Code})
	codes := make(map[string]int)
	foundGerman := false
	for _, choice := range choices {
		codes[choice.Code]++
		if choice.Code == "de" {
			foundGerman = strings.Contains(choice.Search, "German") && strings.Contains(choice.Search, "Deutsch")
		}
	}
	s.Equal(1, codes["en"])
	s.Equal(1, codes["ru"])
	s.True(foundGerman)
	s.NoError(Validate("de"))
	s.Error(Validate("de-DE"))
}

func (s *contentLanguageSuite) TestInvalidSavedValueFallsBackAndIsNotReplacedUntilActivation() {
	root := s.T().TempDir()
	values := testPreferences(s.T(), root)
	s.Require().NoError(values.Update(func(values map[string]json.RawMessage) error {
		values[key] = json.RawMessage(`"unsupported"`)
		return nil
	}))
	controller := New(values)
	state := controller.Snapshot()
	s.Equal(Default, state.Committed)
	s.True(state.Invalid)
	s.NotEmpty(state.Error)
	settings, err := values.Read()
	s.Require().NoError(err)
	s.Equal(`"unsupported"`, string(settings[key]))
	s.NoError(controller.Save("ru"))
	settings, err = values.Read()
	s.Require().NoError(err)
	s.Equal(`"ru"`, string(settings[key]))
	s.False(controller.Snapshot().Invalid)
}

func (s *contentLanguageSuite) TestSavePreservesUnknownKeysAndPendingCanRevert() {
	root := s.T().TempDir()
	valuesStore := testPreferences(s.T(), root)
	s.Require().NoError(valuesStore.Update(func(values map[string]json.RawMessage) error {
		values["unknown"] = json.RawMessage(`{"keep":true}`)
		return nil
	}))
	controller := New(valuesStore)
	s.NoError(controller.Save("de"))
	state := controller.Snapshot()
	s.Equal("de", state.Committed)
	s.Equal(Default, state.Effective)
	s.True(state.RestartRequired)
	s.NoError(controller.Save(Default))
	s.False(controller.Snapshot().RestartRequired)
	values, err := valuesStore.Read()
	s.Require().NoError(err)
	s.JSONEq(`{"keep":true}`, string(values["unknown"]))
}

func (s *contentLanguageSuite) TestFailedSaveRetainsConfirmedChoice() {
	root := s.T().TempDir()
	controller := New(failingValues{Values: testPreferences(s.T(), root)})
	err := controller.Save("de")
	s.Error(err)
	state := controller.Snapshot()
	s.Equal(Default, state.Committed)
	s.False(state.Busy)
	s.NotEmpty(state.Error)
}
