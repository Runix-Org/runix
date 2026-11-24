package product

import (
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/calculator"
	"runix/internal/formattinglocale"
	"runix/internal/ui/localeformat"
)

type calculatorViewSuite struct{ suite.Suite }

func TestCalculatorViewSuite(t *testing.T) { suite.Run(t, new(calculatorViewSuite)) }

func (s *calculatorViewSuite) TestCapturedCommandsRejectReplacedOrInactiveAnswer() {
	state := calculator.Snapshot{InputRevision: 7, CalculationRevision: 12, Status: calculator.QueryReady}
	for _, action := range []string{"copy", "copy-expression", "put-answer"} {
		s.Run(action, func() {
			captured := calculatorCommand{Action: action, InputRevision: 7, ResultRevision: 12}
			s.True(validCalculatorTarget(state, captured, true))
			changed := state
			changed.InputRevision++
			s.False(validCalculatorTarget(changed, captured, true), "a captured pointer or Actions target is obsolete")
			changed = state
			changed.CalculationRevision++
			s.False(validCalculatorTarget(changed, captured, true), "a refreshed answer invalidates the old target")
			s.False(validCalculatorTarget(state, captured, false), "a hidden screen cannot copy")
			for _, status := range []calculator.QueryStatus{
				calculator.QueryLoading, calculator.QueryHidden, calculator.QueryInactive,
			} {
				changed = state
				changed.Status = status
				s.False(validCalculatorTarget(changed, captured, true), "no previous-answer fallback")
			}
		})
	}
}

func (s *calculatorViewSuite) TestStaleWarningKeepsUnknownDatesAndAvailableDataSeparate() {
	available := time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)
	format := localeformat.New(formattinglocale.Policy{Time: "de-DE", Numeric: "de-DE", Monetary: "de-DE"})
	defer format.Close()
	warning := currencyWarning([]calculator.CurrencyFreshness{{Stale: true, AvailableAt: available}}, format)
	s.Contains(warning, "Quote date: unknown")
	s.Contains(warning, "Last checked: unknown")
	s.Contains(warning, "Available data: "+format.Date(available))
	s.NotContains(warning, "0001")
	s.Empty(currencyWarning([]calculator.CurrencyFreshness{{Fresh: true, AvailableAt: available}}, format))
}

func (s *calculatorViewSuite) TestSettingsRejectsStaleHiddenAndBusyCommands() {
	v := &calculatorView{settingsActive: true}
	v.value.Settings.Revision = 8
	for _, action := range []string{"probe", "interval", "settings-refresh-rates"} {
		s.Run(action, func() {
			command := calculatorCommand{Action: action, SettingsRevision: 7}
			s.False(v.settingsCommand(command), "replaced form state cannot execute an old action")
			command.SettingsRevision = 8
			v.settingsActive = false
			s.False(v.settingsCommand(command), "leaving Settings invalidates captured work")
			v.settingsActive = true
			v.value.Settings.Busy = true
			s.False(v.settingsCommand(command), "a second action cannot overlap the current operation")
			v.value.Settings.Busy = false
		})
	}
}
