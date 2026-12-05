package product

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/calculator"
	"runix/internal/datadb"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/usage"
)

type currencyFeedbackSuite struct{ suite.Suite }

func TestCurrencyFeedbackSuite(t *testing.T) { suite.Run(t, new(currencyFeedbackSuite)) }

func (s *currencyFeedbackSuite) TestOneHistoryEntryThroughStagesAndTerminalOutcomes() {
	for _, test := range []struct {
		name     string
		event    calculator.CurrencyOperation
		severity notifications.Severity
	}{
		{name: "success", severity: notifications.Success},
		{
			name: "partial", event: calculator.CurrencyOperation{Committed: true, Err: errors.New("private-url")},
			severity: notifications.Warning,
		},
		{
			name: "failure", event: calculator.CurrencyOperation{Err: errors.New("password=secret")},
			severity: notifications.Error,
		},
		{name: "cancel", event: calculator.CurrencyOperation{Cancelled: true}, severity: notifications.Info},
	} {
		s.Run(test.name, func() {
			publisher := notifications.New()
			defer publisher.Close()
			feedback := currencyFeedback{publisher: publisher, operations: make(map[uint64]uint64)}
			feedback.operation(calculator.CurrencyOperation{ID: 7, Stage: "preparing"})
			entries := publisher.Snapshot()
			s.Require().Len(entries, 1)
			id := entries[0].ID
			s.Equal(notifications.Progress, entries[0].Severity)
			s.Contains(entries[0].Actions, notifications.Action{
				ID: "cancel-rates", Label: "Cancel Operation", Kind: "cancel", Enabled: true,
			})
			feedback.operation(calculator.CurrencyOperation{ID: 7, Stage: "downloading"})
			feedback.operation(calculator.CurrencyOperation{ID: 7, Stage: "applying"})
			applying, found := publisher.Get(id)
			s.Require().True(found)
			for _, action := range applying.Actions {
				s.NotEqual("cancel", action.Kind)
			}
			event := test.event
			event.ID, event.Stage = 7, "finished"
			feedback.operation(event)
			entries = publisher.Snapshot()
			s.Require().Len(entries, 1)
			s.Equal(id, entries[0].ID)
			s.Equal(uint64(1), entries[0].Count)
			s.Equal(test.severity, entries[0].Severity)
			s.False(entries[0].CompletedAt.IsZero())
			projection, eligible := entries[0].PersistentProjection()
			s.True(eligible)
			s.NotContains(projection.Title+projection.Message+projection.Details, "private-url")
			s.NotContains(projection.Title+projection.Message+projection.Details, "secret")
			if event.Err != nil {
				s.Equal(event.Err.Error(), entries[0].SessionDetails)
			}
		})
	}
}

func (s *currencyFeedbackSuite) TestShutdownLeavesProgressAndRejectsRetryAfterClose() {
	publisher := notifications.New()
	defer publisher.Close()
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	state, err := usage.Open(ctx, usage.Environment{StateHome: s.T().TempDir()})
	s.Require().NoError(err)
	currency, err := calculator.NewCurrencyService(&calculator.Runtime{}, preferences.NewDatabase(data),
		preferences.NewDatabase(state), calculator.CurrencyOptions{})
	s.Require().NoError(err)
	defer func() {
		currency.Close()
		s.NoError(state.Close(context.Background()))
		s.NoError(data.Close(context.Background()))
	}()
	feedback := currencyFeedback{
		publisher: publisher, currency: currency, runtime: &calculator.Runtime{}, operations: make(map[uint64]uint64),
	}
	feedback.operation(calculator.CurrencyOperation{ID: 1, Stage: "preparing"})
	feedback.operation(calculator.CurrencyOperation{ID: 1, Stage: "finished", Shutdown: true})
	entries := publisher.Snapshot()
	s.Require().Len(entries, 1)
	s.Equal(notifications.Progress, entries[0].Severity)
	s.True(entries[0].CompletedAt.IsZero())
	feedback.operation(calculator.CurrencyOperation{ID: 2, Stage: "preparing"})
	feedback.operation(calculator.CurrencyOperation{ID: 2, Stage: "finished", Err: errors.New("offline")})
	entries = publisher.Snapshot()
	s.Require().Len(entries, 2)
	entry := entries[1]
	currency.Close()
	_, accepted := publisher.DispatchAction(notifications.ActionRequest{
		ID: entry.ID, Revision: entry.ActionRevision, ActionID: "retry-rates",
	})
	s.False(accepted)
}
