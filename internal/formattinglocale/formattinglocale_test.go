package formattinglocale

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/preferences"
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
	values := s.sqlPreferences(root)
	controller := New(values, s.catalog, Environment{Time: "en_US"})
	s.Equal("system", controller.Snapshot().Committed)
	s.Equal(Policy{"en-US", "C", "C"}, controller.Effective())
	settings, err := values.Read()
	s.Require().NoError(err)
	s.Empty(settings)
	s.Require().NoError(values.Update(func(settings map[string]json.RawMessage) error {
		settings["formatting_locale"] = json.RawMessage(`"xx-zz"`)
		settings["content_language"] = json.RawMessage(`"ru"`)
		settings["other"] = json.RawMessage(`7`)
		return nil
	}))
	env := Environment{Time: "en_US.UTF-8", Numeric: "ru_RU", Monetary: "ar_EG"}
	controller = New(values, s.catalog, env)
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
	settings, err = values.Read()
	s.Require().NoError(err)
	s.Equal(`"ru"`, string(settings["content_language"]))
	s.Equal(`7`, string(settings["other"]))
	s.Equal(`"en-GB"`, string(settings["formatting_locale"]))
}

func (s *FormattingLocaleSuite) TestSaveFailureKeepsConfirmedChoice() {
	data, err := datadb.Open(s.T().Context(), datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	controller := New(preferences.NewDatabase(data), s.catalog, Environment{})
	s.Require().NoError(data.Close(context.Background()))
	s.Error(controller.Save("en-US"))
	s.Equal("system", controller.Snapshot().Committed)
	s.False(controller.Snapshot().Busy)
}

func (s *FormattingLocaleSuite) sqlPreferences(root string) *preferences.Database {
	s.T().Helper()
	data, err := datadb.Open(s.T().Context(), datadb.Environment{DataHome: root})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	return preferences.NewDatabase(data)
}
