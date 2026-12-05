package product

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/confirmation"
	"runix/internal/usage"
)

type rankingResetSuite struct{ suite.Suite }

func TestRankingResetSuite(t *testing.T) { suite.Run(t, new(rankingResetSuite)) }

func (s *rankingResetSuite) TestGlobalResetConfirmationStartsOnCancelAndCancellationChangesNothing() {
	history := testPreferenceSession(s.T(), usage.Environment{StateHome: s.T().TempDir()})
	defer history.Close()
	s.Require().Eventually(func() bool { return history.RankingReset().Known() }, 2*time.Second, time.Millisecond)

	decisions := confirmation.New()
	defer decisions.Close()
	presenter, err := decisions.Attach()
	s.Require().NoError(err)
	defer presenter.Close()
	presenter.SetVisible(true)

	before := history.RankingReset()
	adapter := &rankingResetAdapter{history: history, confirmations: decisions}
	s.True(adapter.confirmGlobal(before.Operation().ID, "selected-item"))
	s.Require().Eventually(func() bool {
		_, active := presenter.Current()
		return active
	}, time.Second, time.Millisecond)
	presentation, active := presenter.Current()
	s.Require().True(active)
	s.Equal(confirmation.Destructive, presentation.Kind)
	s.Equal(confirmation.CancelAction, presentation.InitialAction)
	s.NotContains(presentation.Message, "selected-item")
	s.True(presenter.Resolve(presentation.ID, confirmation.Cancelled))
	s.Require().Eventually(func() bool {
		_, active := presenter.Current()
		return !active
	}, time.Second, time.Millisecond)

	after := history.RankingReset()
	s.Equal(before.Revision(), after.Revision())
	s.Equal(before.Operation().ID, after.Operation().ID)
}
