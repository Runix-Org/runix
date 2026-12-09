package product

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/calculator"
)

type calculatorSettingsSnapshotSuite struct{ suite.Suite }

func TestCalculatorSettingsSnapshotSuite(t *testing.T) {
	suite.Run(t, new(calculatorSettingsSnapshotSuite))
}

func (s *calculatorSettingsSnapshotSuite) TestSummaryPreservesSuccessfulCheckAfterPartialFailure() {
	now := time.Date(2026, time.December, 10, 18, 0, 0, 0, time.Local)
	checked := time.Date(2026, time.December, 5, 14, 30, 0, 0, time.Local)
	sources := []calculator.CurrencyFreshness{
		{Index: 1, CheckedAt: checked, Stale: true, Error: "download failed"},
		{Index: 2, Unknown: true},
	}
	message := calculatorRatesSummary(sources, false, "partial refresh failed", now)
	s.Contains(message, "Could not update exchange rates.")
	s.Contains(message, "Last successful source update: Dec 5, 2026, 14:30")
}

func (s *calculatorSettingsSnapshotSuite) TestPendingAndStaleSummariesKeepLastSuccess() {
	now := time.Date(2026, time.December, 10, 18, 0, 0, 0, time.Local)
	today := now.Add(-time.Hour)
	sources := []calculator.CurrencyFreshness{{CheckedAt: today, Stale: true}}
	pending := calculatorRatesSummary(sources, true, "", now)
	s.Contains(pending, "Updating exchange rates…")
	s.Contains(pending, "Last updated: Today, 17:00")
	stale := calculatorRatesSummary(sources, false, "", now)
	s.Contains(stale, "Exchange rates may be out of date.")
	s.Contains(stale, "Last updated: Today, 17:00")
}

func (s *calculatorSettingsSnapshotSuite) TestSummaryUsesCheckedAtAndReportsNoSuccessfulCheck() {
	now := time.Date(2026, time.December, 10, 18, 0, 0, 0, time.Local)
	yesterday := now.AddDate(0, 0, -1).Add(-time.Hour)
	s.Equal("Yesterday, 17:00", calculatorLocalDateTime(yesterday, now))
	s.Equal("Exchange rates have not been updated yet.", calculatorRatesSummary(
		[]calculator.CurrencyFreshness{{AvailableAt: now.Add(-time.Hour), Unknown: true}}, false, "", now,
	))
}

func (s *calculatorSettingsSnapshotSuite) TestDateOnlyPublicationKeepsItsDayInEnglish() {
	quote := time.Date(2026, time.December, 10, 23, 30, 0, 0, time.FixedZone("late", -8*60*60))
	s.Equal("Dec 10, 2026", calculatorDisplayDate(quote, true))
	s.NotContains(calculatorDisplayDate(quote, false), "декабря")
	s.Contains(calculatorDisplayDate(quote, false), "2026")
	s.Equal("unknown", calculatorDisplayDate(time.Time{}, false))
}
