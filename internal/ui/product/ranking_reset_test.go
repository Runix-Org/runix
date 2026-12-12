package product

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/confirmation"
	"runix/internal/launchable"
	"runix/internal/usage"
)

type rankingResetSuite struct{ suite.Suite }

func TestRankingResetSuite(t *testing.T) { suite.Run(t, new(rankingResetSuite)) }

func (s *rankingResetSuite) TestResetConfirmationStartsOnCancelAndCancellationChangesNothing() {
	history := testPreferenceSession(s.T(), usage.Environment{StateHome: s.T().TempDir()})
	defer history.Close()
	s.Require().Eventually(func() bool { return history.RankingReset().Known() }, 2*time.Second, time.Millisecond)

	decisions := confirmation.New()
	defer decisions.Close()
	presenter, err := decisions.Attach()
	s.Require().NoError(err)
	defer presenter.Close()
	presenter.SetVisible(true)

	adapter := &rankingResetAdapter{history: history, confirmations: decisions}
	before := history.RankingReset()
	for _, target := range []struct {
		name     string
		identity launchable.Identity
		message  string
	}{
		{
			name: "item", identity: launchable.Identity{ProviderID: "desktop", ItemID: "captured-item"},
			message: "This clears learned search ranking for “Editor”.",
		},
		{name: "global", message: "This clears learned search ranking for all items."},
	} {
		s.Run(target.name, func() {
			s.True(adapter.confirmReset(before.Operation().ID, target.identity, "selected-item", "Editor"))
			s.Require().Eventually(func() bool {
				_, active := presenter.Current()
				return active
			}, time.Second, time.Millisecond)
			presentation, active := presenter.Current()
			s.Require().True(active)
			s.Equal(confirmation.Destructive, presentation.Kind)
			s.Equal(confirmation.CancelAction, presentation.InitialAction)
			s.Contains(presentation.Message, target.message)
			s.NotContains(presentation.Message, "selected-item")
			s.True(presenter.Resolve(presentation.ID, confirmation.Cancelled))
			s.Require().Eventually(func() bool {
				_, active := presenter.Current()
				return !active
			}, time.Second, time.Millisecond)
			after := history.RankingReset()
			s.Equal(before.Revision(), after.Revision())
			s.Equal(before.Operation().ID, after.Operation().ID)
		})
	}
}

func (s *rankingResetSuite) TestStaleConfirmationCannotResetCapturedTarget() {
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
	target := launchable.Identity{ProviderID: "desktop", ItemID: "captured-item"}
	adapter := &rankingResetAdapter{history: history, confirmations: decisions}
	s.True(adapter.confirmReset(before.Operation().ID, target, "selected-item", "Editor"))
	s.Require().Eventually(func() bool {
		_, active := presenter.Current()
		return active
	}, time.Second, time.Millisecond)
	presentation, active := presenter.Current()
	s.Require().True(active)

	other := launchable.Identity{ProviderID: "desktop", ItemID: "other-item"}
	_, err = history.ResetRanking(other)
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		return !history.RankingReset().Operation().Pending &&
			history.RankingReset().Operation().ID != before.Operation().ID
	}, time.Second, time.Millisecond)
	s.True(presenter.Resolve(presentation.ID, confirmation.Confirmed))
	s.Require().Eventually(func() bool {
		_, active := presenter.Current()
		return !active
	}, time.Second, time.Millisecond)
	s.Equal(other, history.RankingReset().Operation().Identity)
}
