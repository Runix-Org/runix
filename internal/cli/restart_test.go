package cli

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/commands"
	"runix/internal/contentlanguage"
	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/uiscale"
)

type restartSuite struct{ suite.Suite }

func TestRestartSuite(t *testing.T) { suite.Run(t, new(restartSuite)) }

func (s *restartSuite) settings() *preferences.Database {
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	return preferences.NewDatabase(data)
}

func (s *restartSuite) TestSavedScaleIsCommittedAcrossFreshStart() {
	settings := s.settings()
	s.Require().NoError(uiscale.Save(settings, 150))
	s.T().Setenv("QT_SCALE_FACTOR", "1.5")
	plan := &restartPlan{settings: settings}
	options := plan.scaleOptions()
	s.NoError(options.LoadError)
	s.Equal(float64(150), options.Percent)
	s.Equal(float64(150), options.EffectivePercent)
}

func (s *restartSuite) TestFailedSaveDoesNotReplacePersistedScale() {
	settings := s.settings()
	s.Require().NoError(settings.Update(func(values map[string]json.RawMessage) error {
		values["interface_scale_percent"] = json.RawMessage("126")
		return nil
	}))
	plan := &restartPlan{settings: settings}
	s.Error(plan.save(150))
	values, err := settings.Read()
	s.Require().NoError(err)
	s.JSONEq(`126`, string(values["interface_scale_percent"]))
	_, _, err = uiscale.Load(settings)
	s.Error(err)
}

func (s *restartSuite) TestSavingDifferentIntentDoesNotRestartAndLoadsNextStart() {
	settings := s.settings()
	s.T().Setenv("QT_SCALE_FACTOR", "1.25")
	plan := &restartPlan{settings: settings}
	options := plan.scaleOptions()
	s.Equal(float64(125), options.EffectivePercent)
	s.Equal(float64(125), options.Percent)
	s.NoError(plan.save(150))
	s.False(plan.requested)
	stored, saved, err := uiscale.Load(settings)
	s.Require().NoError(err)
	s.True(saved)
	s.Equal(150, stored)

	fresh := &restartPlan{settings: settings}
	next := fresh.scaleOptions()
	s.NoError(next.LoadError)
}

func (s *restartSuite) TestContentLanguageRestartPreservesScaleAndReturnsToSetting() {
	settings := s.settings()
	s.Require().NoError(uiscale.Save(settings, 150))
	s.Require().NoError(contentlanguage.Save(settings, "de"))
	plan := &restartPlan{settings: settings, endpoint: "/tmp/private-activation.sock", command: &Command{}}
	s.Require().NoError(plan.prepare("general", "content-language"))
	s.True(plan.requested)
	s.Equal([]string{"cmd", "full", "--page", "settings", "--anchor", "content-language"}, plan.args[3:])
	operation, err := commands.Resolve(commands.Request{Kind: "cmd", Name: "full", Args: plan.args[5:]})
	s.Require().NoError(err)
	s.Equal("settings:general#content-language", operation)
	code, err := contentlanguage.Load(settings)
	s.Require().NoError(err)
	s.Equal("de", code)
	percent, saved, err := uiscale.Load(settings)
	s.Require().NoError(err)
	s.True(saved)
	s.Equal(150, percent)
}
