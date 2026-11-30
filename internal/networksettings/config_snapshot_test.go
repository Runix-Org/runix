package networksettings

import (
	"context"

	"runix/internal/preferences"
)

func (s *settingsSuite) TestModeSnapshotIsPureAndSubscriptionsReportCommittedModes() {
	manager, err := newManager(preferences.New(s.T().TempDir()), &memorySecrets{})
	s.Require().NoError(err)
	defer manager.Close()
	changes, unsubscribe := manager.SubscribeConfig()
	defer unsubscribe()

	s.Equal("system", manager.ModeSnapshot())
	s.Require().NoError(manager.Save(context.Background(), Config{Mode: "direct"}, "", false))
	s.Equal("direct", manager.ModeSnapshot())
	select {
	case <-changes:
	default:
		s.Fail("committed network mode change was not published")
	}
}
