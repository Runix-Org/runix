package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/commands"
	"runix/internal/contentlanguage"
	"runix/internal/uiscale"
)

type restartSuite struct{ suite.Suite }

func TestRestartSuite(t *testing.T) { suite.Run(t, new(restartSuite)) }

func (s *restartSuite) TestSavedScaleIsCommittedAcrossFreshStart() {
	root := s.T().TempDir()
	s.Require().NoError(uiscale.Save(root, 150))
	s.T().Setenv("XDG_CONFIG_HOME", root)
	s.T().Setenv("QT_SCALE_FACTOR", "1.5")
	plan := &restartPlan{root: root}
	options := plan.scaleOptions()
	s.NoError(options.LoadError)
	s.Equal(float64(150), options.Percent)
	s.Equal(float64(150), options.EffectivePercent)
}

func (s *restartSuite) TestFailedSaveDoesNotReplacePersistedScale() {
	root := s.T().TempDir()
	path := filepath.Join(root, "runix", "config.json")
	s.Require().NoError(os.MkdirAll(filepath.Dir(path), 0o700))
	s.Require().NoError(os.WriteFile(path, []byte(`{"interface_scale_percent":126}`), 0o600))
	plan := &restartPlan{root: root}
	s.Error(plan.save(150))
	data, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.JSONEq(`{"interface_scale_percent":126}`, string(data))
	_, _, err = uiscale.Load(root)
	s.Error(err)
}

func (s *restartSuite) TestSavingDifferentIntentDoesNotRestartAndLoadsNextStart() {
	root := s.T().TempDir()
	s.T().Setenv("QT_SCALE_FACTOR", "1.25")
	plan := &restartPlan{root: root}
	options := plan.scaleOptions()
	s.Equal(float64(125), options.EffectivePercent)
	s.Equal(float64(125), options.Percent)
	s.NoError(plan.save(150))
	s.False(plan.requested)
	stored, saved, err := uiscale.Load(root)
	s.Require().NoError(err)
	s.True(saved)
	s.Equal(150, stored)

	fresh := &restartPlan{root: root}
	next := fresh.scaleOptions()
	s.NoError(next.LoadError)
}

func (s *restartSuite) TestContentLanguageRestartPreservesScaleAndReturnsToSetting() {
	root := s.T().TempDir()
	s.Require().NoError(uiscale.Save(root, 150))
	s.Require().NoError(contentlanguage.Save(root, "de"))
	plan := &restartPlan{root: root, endpoint: "/tmp/private-activation.sock", command: &Command{}}
	s.Require().NoError(plan.prepare("general", "content-language"))
	s.True(plan.requested)
	s.Equal([]string{"cmd", "full", "--page", "settings", "--anchor", "content-language"}, plan.args[3:])
	operation, err := commands.Resolve(commands.Request{Kind: "cmd", Name: "full", Args: plan.args[5:]})
	s.Require().NoError(err)
	s.Equal("settings:general#content-language", operation)
	code, err := contentlanguage.Load(root)
	s.Require().NoError(err)
	s.Equal("de", code)
	percent, saved, err := uiscale.Load(root)
	s.Require().NoError(err)
	s.True(saved)
	s.Equal(150, percent)
}
