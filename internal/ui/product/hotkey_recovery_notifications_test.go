package product

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/hotkeysettings"
	"runix/internal/notifications"
)

type hotkeyRecoveryNotificationsSuite struct{ suite.Suite }

func TestHotkeyRecoveryNotificationsSuite(t *testing.T) {
	suite.Run(t, new(hotkeyRecoveryNotificationsSuite))
}

func (s *hotkeyRecoveryNotificationsSuite) TestStartupProblemsPublishOneTypedReviewAction() {
	publisher := notifications.New()
	defer publisher.Close()
	notifier := hotkeyRecoveryNotifications{publisher: publisher}

	s.False(notifier.observe(hotkeysettings.UISnapshot{}), "pending startup must not publish")
	snapshot := hotkeysettings.UISnapshot{
		StartupComplete: true,
		Problems:        []hotkeysettings.RecoveryProblem{{Reason: "unavailable"}, {Reason: "conflict"}},
	}
	s.True(notifier.observe(snapshot))
	s.False(notifier.observe(snapshot), "later snapshots must not repeat startup feedback")

	entries := publisher.Snapshot()
	s.Require().Len(entries, 1)
	s.Equal(notifications.Warning, entries[0].Severity)
	s.Contains(entries[0].Message, "2 saved shortcut assignments need attention")
	s.Equal([]notifications.Action{{
		ID: "review-shortcuts", Label: "Review Global Hotkeys", Kind: "route",
		Section: hotkeyRecoveryRoute, Enabled: true,
	}}, entries[0].Actions)
}

func (s *hotkeyRecoveryNotificationsSuite) TestHealthyStartupDoesNotNotifyForLaterInteractiveFailure() {
	publisher := notifications.New()
	defer publisher.Close()
	notifier := hotkeyRecoveryNotifications{publisher: publisher}

	s.False(notifier.observe(hotkeysettings.UISnapshot{StartupComplete: true}))
	s.False(notifier.observe(hotkeysettings.UISnapshot{
		StartupComplete: true,
		Problems:        []hotkeysettings.RecoveryProblem{{Reason: "unavailable"}},
	}), "a later interactive failure is not startup feedback")
	s.Empty(publisher.Snapshot())
}

func (s *hotkeyRecoveryNotificationsSuite) TestRepairRequiredPublishesWithoutInventingTargetProblems() {
	publisher := notifications.New()
	defer publisher.Close()
	notifier := hotkeyRecoveryNotifications{publisher: publisher}
	snapshot := hotkeysettings.UISnapshot{StartupComplete: true, RepairRequired: true}

	s.True(notifier.observe(snapshot))
	entries := publisher.Snapshot()
	s.Require().Len(entries, 1)
	s.Equal("Shortcut status could not be loaded", entries[0].Title)
	s.Contains(entries[0].Message, "Check DATA storage, then restart runix")
}
