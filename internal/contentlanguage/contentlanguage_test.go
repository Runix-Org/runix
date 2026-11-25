package contentlanguage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/preferences"
)

type contentLanguageSuite struct{ suite.Suite }

func TestContentLanguageSuite(t *testing.T) { suite.Run(t, new(contentLanguageSuite)) }

func (s *contentLanguageSuite) TestAbsentPreferenceDefaultsWithoutWritingFreshOrExistingConfig() {
	for _, existing := range []bool{false, true} {
		root := s.T().TempDir()
		config := filepath.Join(root, "runix", "config.json")
		if existing {
			s.Require().NoError(os.MkdirAll(filepath.Dir(config), 0o700))
			s.Require().NoError(os.WriteFile(config, []byte(`{"other":true}`), 0o600))
		}
		controller := New(root)
		s.Equal(Default, controller.Snapshot().Committed)
		s.NoError(controller.Save(Default))
		if existing {
			data, err := os.ReadFile(config)
			s.Require().NoError(err)
			s.JSONEq(`{"other":true}`, string(data))
		} else {
			s.NoFileExists(config)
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
	s.Require().NoError(preferences.New(root).Update(func(values map[string]json.RawMessage) error {
		values[key] = json.RawMessage(`"unsupported"`)
		return nil
	}))
	controller := New(root)
	state := controller.Snapshot()
	s.Equal(Default, state.Committed)
	s.True(state.Invalid)
	s.NotEmpty(state.Error)
	values, err := preferences.New(root).Read()
	s.Require().NoError(err)
	s.Equal(`"unsupported"`, string(values[key]))
	s.NoError(controller.Save("ru"))
	values, err = preferences.New(root).Read()
	s.Require().NoError(err)
	s.Equal(`"ru"`, string(values[key]))
	s.False(controller.Snapshot().Invalid)
}

func (s *contentLanguageSuite) TestSavePreservesUnknownKeysAndPendingCanRevert() {
	root := s.T().TempDir()
	s.Require().NoError(preferences.New(root).Update(func(values map[string]json.RawMessage) error {
		values["unknown"] = json.RawMessage(`{"keep":true}`)
		return nil
	}))
	controller := New(root)
	s.NoError(controller.Save("de"))
	state := controller.Snapshot()
	s.Equal("de", state.Committed)
	s.Equal(Default, state.Effective)
	s.True(state.RestartRequired)
	s.NoError(controller.Save(Default))
	s.False(controller.Snapshot().RestartRequired)
	values, err := preferences.New(root).Read()
	s.Require().NoError(err)
	s.JSONEq(`{"keep":true}`, string(values["unknown"]))
}

func (s *contentLanguageSuite) TestFailedSaveRetainsConfirmedChoice() {
	root := s.T().TempDir()
	controller := New(root)
	s.Require().NoError(os.MkdirAll(filepath.Join(root, "runix"), 0o700))
	s.Require().NoError(os.WriteFile(filepath.Join(root, "runix", "config.json"), []byte("{broken"), 0o600))
	err := controller.Save("de")
	s.Error(err)
	state := controller.Snapshot()
	s.Equal(Default, state.Committed)
	s.False(state.Busy)
	s.NotEmpty(state.Error)
}
