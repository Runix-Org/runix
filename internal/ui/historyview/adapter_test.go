package historyview

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
	"runix/internal/ui/localeformat"
)

type HistoryProjectionSuite struct{ suite.Suite }

func TestHistoryProjectionSuite(t *testing.T) { suite.Run(t, new(HistoryProjectionSuite)) }

func (s *HistoryProjectionSuite) TestProjectionUsesNewestFirstAndLocalCalendarGroups() {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	format := localeformat.New(formattinglocale.Policy{Time: "en-GB", Numeric: "en-GB", Monetary: "en-GB"})
	defer format.Close()
	entries := []notifications.Entry{
		{ID: 3, Severity: notifications.Error, CreatedAt: now},
		{ID: 2, Severity: notifications.Warning, CreatedAt: now.AddDate(0, 0, -1)},
		{ID: 1, Severity: notifications.Info, CreatedAt: now.AddDate(0, 0, -2)},
	}

	rows := project(entries, now, format)
	s.Require().Len(rows, 3)
	s.Equal(uint64(3), rows[0].ID)
	s.Equal("error", rows[0].Icon)
	s.Equal("Today", rows[0].Day)
	s.Equal(uint64(2), rows[1].ID)
	s.Equal("Yesterday", rows[1].Day)
	s.Equal(uint64(1), rows[2].ID)
	s.Equal("Earlier", rows[2].Day)
	s.Equal(format.CompactDateTime(now), rows[0].LocalTime)
}

func (s *HistoryProjectionSuite) TestMaximumUnsignedCountKeepsExactLocalizedValue() {
	now := time.Now()
	format := localeformat.New(formattinglocale.Policy{Time: "en-GB", Numeric: "en-GB", Monetary: "en-GB"})
	defer format.Close()
	const maximum = ^uint64(0)
	entries := []notifications.Entry{{ID: 1, CreatedAt: now, Count: maximum}}
	rows := project(entries, now, format)
	s.Require().Len(rows, 1)
	s.Equal("18,446,744,073,709,551,615", rows[0].CountText)
	s.True(rows[0].Repeated)
	s.Equal(maximum, rows[0].Count)
	s.Equal(maximum, entries[0].Count)
}

func (s *HistoryProjectionSuite) TestLocaleKeepsDSTDayMembershipAndStoredInstants() {
	zone, err := time.LoadLocation("America/New_York")
	s.Require().NoError(err)
	now := time.Date(2026, 11, 2, 0, 30, 0, 0, zone)
	firstFold := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	secondFold := firstFold.Add(time.Hour)
	entries := []notifications.Entry{
		{ID: 3, CreatedAt: now.UTC()},
		{ID: 2, CreatedAt: secondFold},
		{ID: 1, CreatedAt: firstFold},
	}
	format := localeformat.New(formattinglocale.Policy{Time: "ru-RU", Numeric: "ru-RU", Monetary: "ru-RU"})
	defer format.Close()
	rows := project(entries, now, format)
	s.Require().Len(rows, 3)
	s.Equal("Today", rows[0].Day)
	s.Equal("Yesterday", rows[1].Day)
	s.Equal("Yesterday", rows[2].Day)
	s.Equal(format.CompactDateTime(secondFold.In(zone)), rows[1].LocalTime)
	s.Equal(secondFold, rows[1].CreatedAt)
	s.Equal(firstFold, rows[2].CreatedAt)
}

func (s *HistoryProjectionSuite) TestProjectionBoundsCompletedHistoryAndRetainsLiveProgress() {
	now := time.Now()
	format := localeformat.New(formattinglocale.Policy{Time: "C", Numeric: "C", Monetary: "C"})
	defer format.Close()
	entries := make([]notifications.Entry, 501)
	for i := range entries {
		entries[i] = notifications.Entry{
			ID: uint64(501 - i), Severity: notifications.Success, CreatedAt: now, CompletedAt: now,
		}
	}
	rows := project(entries, now, format)
	s.Require().Len(rows, 500)
	s.Equal(uint64(501), rows[0].ID)
	s.Equal(uint64(2), rows[len(rows)-1].ID)

	entries[len(entries)-1] = notifications.Entry{ID: 900, Severity: notifications.Progress, CreatedAt: now}
	rows = project(entries, now, format)
	s.Require().Len(rows, 501)
	s.Equal(uint64(900), rows[len(rows)-1].ID)
}

func (s *HistoryProjectionSuite) TestCurrentRejectsStaleRevisionAndServiceMutation() {
	service := notifications.New()
	s.T().Cleanup(service.Close)
	id, created := service.Create(notifications.Message{
		Source: "fixture", Severity: notifications.Error, Title: "Current",
	})
	s.Require().True(created)
	entry, ok := service.Get(id)
	s.Require().True(ok)
	a := &Adapter{
		service: service, inputAllowed: true, interactionActive: true,
		state: state{Revision: 8, Entries: []row{{Entry: entry}}},
	}
	_, ok = a.current(command{ID: id, Revision: 7})
	s.False(ok)
	_, ok = a.current(command{ID: id, Revision: 8})
	s.True(ok)
	_, ok = a.current(command{ID: id + 1, Revision: 8})
	s.False(ok, "a captured ID must not retarget another row")
	a.state.Busy = true
	_, ok = a.current(command{ID: id, Revision: 8})
	s.False(ok)
	a.state.Busy, a.interactionActive = false, false
	_, ok = a.current(command{ID: id, Revision: 8})
	s.False(ok)
	a.interactionActive = true
	service.MarkRead(id)
	_, ok = a.current(command{ID: id, Revision: 8})
	s.False(ok, "an externally changed record must not use an old captured snapshot")
}

func (s *HistoryProjectionSuite) TestLiveProgressChangesDoNotInvalidateActions() {
	now := time.Now()
	first, second := 0.2, 0.8
	before := row{Entry: notifications.Entry{ID: 4, Severity: notifications.Progress, Progress: &first, UpdatedAt: now}}
	after := row{Entry: notifications.Entry{
		ID: 4, Severity: notifications.Progress, Progress: &second, UpdatedAt: now.Add(time.Second),
	}}
	s.True(sameActions([]row{after}, []row{before}))
	after.Count++
	s.False(sameActions([]row{after}, []row{before}))
}
