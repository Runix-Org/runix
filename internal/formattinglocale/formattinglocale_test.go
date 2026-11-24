package formattinglocale

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type FormattingLocaleSuite struct {
	suite.Suite
	catalog *Catalog
}

func (s *FormattingLocaleSuite) SetupTest() {
	s.catalog = NewCatalog([]Choice{
		{Code: "en-US", Label: "English (United States)", Search: "English United States en-US"},
		{Code: "en-GB", Label: "English (United Kingdom)", Search: "English United Kingdom en-GB"},
		{Code: "ru-RU", Label: "Russian (Russia)", Search: "Russian Русский Russia ru-RU"},
		{Code: "ar-EG", Label: "Arabic (Egypt)", Search: "Arabic مصر Egypt ar-EG"},
		{Code: "sr-Latn-RS", Label: "Serbian (Latin, Serbia)", Search: "Serbian Latin Serbia sr-Latn-RS"},
	})
}

func TestFormattingLocaleSuite(t *testing.T) { suite.Run(t, new(FormattingLocaleSuite)) }

func (s *FormattingLocaleSuite) TestCatalogDeduplicatesPinsSystemAndSorts() {
	choices := s.catalog.Choices()
	s.Require().Equal("system", choices[0].Code)
	s.Require().Equal("ar-EG", choices[1].Code)
	s.Require().NoError(s.catalog.Validate("en-US"))
	s.Require().Error(s.catalog.Validate("en"))
	s.Require().Error(s.catalog.Validate("en-us"))
	s.Require().Error(s.catalog.Validate("EN-US"))
	s.Equal("en-US", choices[3].Code)
	choices[0].Label = "changed"
	s.Equal("System", s.catalog.Choices()[0].Label)
}

func (s *FormattingLocaleSuite) TestResolveSystemCategoriesAndLocaleSyntax() {
	id, err := s.catalog.Resolve("en_US.UTF-8")
	s.Require().NoError(err)
	s.Equal("en-US", id)
	id, err = s.catalog.Resolve("sr_RS.UTF-8@latin")
	s.Require().NoError(err)
	s.Equal("sr-Latn-RS", id)
	_, err = s.catalog.Resolve("sr_RS.UTF-8@euro")
	s.Error(err)
	id, err = s.catalog.Resolve("C")
	s.Require().NoError(err)
	s.Equal("C", id)
	id, err = s.catalog.Resolve("POSIX")
	s.Require().NoError(err)
	s.Equal("C", id)
	policy, status := Resolve(s.catalog, "system", Environment{
		Time: "en_US.UTF-8", Numeric: "ru_RU", Monetary: "ar-EG", Lang: "en_GB",
	})
	s.Equal(Policy{"en-US", "ru-RU", "ar-EG"}, policy)
	s.Empty(status)
	policy, _ = Resolve(s.catalog, "system", Environment{LCAll: "en_GB", Time: "en_US", Numeric: "ru_RU"})
	s.Equal(Policy{"en-GB", "en-GB", "en-GB"}, policy)
	policy, _ = Resolve(s.catalog, "system", Environment{LCAll: "invalid_LOCALE", Time: "en_US", Lang: "en_GB"})
	s.Equal(Policy{"C", "C", "C"}, policy)
	policy, _ = Resolve(s.catalog, "en-GB", Environment{Time: "ru-RU"})
	s.Equal(Policy{"en-GB", "en-GB", "en-GB"}, policy)
}

func (s *FormattingLocaleSuite) TestAbsentDefaultDoesNotWriteAndInvalidIntentPersists() {
	root := s.T().TempDir()
	controller := New(root, s.catalog, Environment{Time: "en_US"})
	s.Equal("system", controller.Snapshot().Committed)
	s.Equal(Policy{"en-US", "C", "C"}, controller.Effective())
	_, err := os.Stat(filepath.Join(root, "runix", "config.json"))
	s.ErrorIs(err, os.ErrNotExist)
	config := filepath.Join(root, "runix", "config.json")
	s.Require().NoError(os.MkdirAll(filepath.Dir(config), 0o700))
	payload, _ := json.Marshal(map[string]any{"formatting_locale": "xx-zz", "content_language": "ru", "other": 7})
	s.Require().NoError(os.WriteFile(config, payload, 0o600))
	env := Environment{Time: "en_US.UTF-8", Numeric: "ru_RU", Monetary: "ar_EG"}
	controller = New(root, s.catalog, env)
	snapshot := controller.Snapshot()
	s.True(snapshot.Invalid)
	s.Equal("xx-zz", snapshot.Committed)
	s.Equal("system", snapshot.Effective)
	s.False(snapshot.RestartRequired)
	s.NotEmpty(snapshot.Error)
	s.Equal(Policy{"en-US", "ru-RU", "ar-EG"}, controller.Effective())
	preview, _ := controller.Preview("system")
	s.Equal(Policy{"en-US", "ru-RU", "ar-EG"}, preview)
	s.Require().NoError(controller.Save("en-GB"))
	s.False(controller.Snapshot().Invalid)
	s.True(controller.Snapshot().RestartRequired)
	var values map[string]any
	data, err := os.ReadFile(config)
	s.Require().NoError(err)
	s.Require().NoError(json.Unmarshal(data, &values))
	s.Equal("ru", values["content_language"])
	s.Equal(float64(7), values["other"])
	s.Equal("en-GB", values["formatting_locale"])
}

func (s *FormattingLocaleSuite) TestSaveFailureKeepsConfirmedChoice() {
	root := filepath.Join(s.T().TempDir(), "not-a-directory")
	s.Require().NoError(os.WriteFile(root, []byte("x"), 0o600))
	controller := New(root, s.catalog, Environment{})
	s.Error(controller.Save("en-US"))
	s.Equal("system", controller.Snapshot().Committed)
	s.False(controller.Snapshot().Busy)
}
