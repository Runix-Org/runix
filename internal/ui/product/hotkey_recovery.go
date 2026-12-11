package product

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"runix/internal/confirmation"
	"runix/internal/hotkeysettings"
	"runix/internal/search"

	"github.com/mappu/miqt/qt6/qml"
)

type hotkeyRecoveryRow struct {
	ID               string                         `json:"id"`
	Title            string                         `json:"title"`
	Target           hotkeysettings.Assignment      `json:"target"`
	Label            string                         `json:"label"`
	Reason           string                         `json:"reason"`
	CanRetry         bool                           `json:"can_retry"`
	Skipped          bool                           `json:"skipped"`
	State            hotkeysettings.OperationResult `json:"state"`
	SourceGeneration uint64                         `json:"source_generation"`
}

func (a *shortcutAdapter) recoveryRows() []hotkeyRecoveryRow {
	rows := make([]hotkeyRecoveryRow, 0, len(a.value.Problems))
	for _, problem := range a.value.Problems {
		generation, _ := a.sourceGeneration(problem.Target)
		label := problem.Target.Label()
		if problem.Target.Preferred == nil {
			label = "Not set"
		}
		rows = append(rows, hotkeyRecoveryRow{
			ID: problem.Target.BindingID(), Title: a.targetTitle(problem.Target), Target: problem.Target,
			Label: label, Reason: problem.Reason, CanRetry: problem.CanRetry,
			Skipped: problem.Skipped, State: problem.State, SourceGeneration: generation,
		})
	}
	return rows
}

func (a *shortcutAdapter) matchRecoveryRows(rows []hotkeyRecoveryRow) []string {
	if a.recoveryIndex == nil || !slices.EqualFunc(rows, a.recoveryIndexedRows,
		func(left, right hotkeyRecoveryRow) bool {
			return left.ID == right.ID && left.Title == right.Title &&
				left.Reason == right.Reason && left.Label == right.Label
		}) {
		records := make([]search.Record, len(rows))
		for i, row := range rows {
			records[i] = search.Record{ID: row.ID, Title: row.Title, Fields: []search.Field{
				{Kind: search.FieldName, Value: row.Title},
				{Kind: search.FieldComment, Value: row.Reason},
				{Kind: search.FieldKeyword, Value: row.Label},
			}}
		}
		policy := search.DefaultPolicy()
		policy.ResultLimit = max(1, len(records))
		a.recoveryIndex = search.NewIndex(records, policy)
		a.recoveryIndexedRows = slices.Clone(rows)
	}
	matches := a.recoveryIndex.Search(context.Background(), a.recoveryQuery)
	ids := make([]string, len(matches))
	for i, match := range matches {
		ids[i] = match.ID
	}
	return ids
}

func (a *shortcutAdapter) installRecoveryGuard(engine *qml.QQmlApplicationEngine) {
	a.recoveryInstanceCurrent = func(instance string) bool {
		roots := engine.RootObjects()
		if len(roots) == 0 {
			return false
		}
		expression := qml.NewQQmlExpression2(engine.RootContext(), roots[0],
			fmt.Sprintf("recoveryCommandCurrent(%q)", instance))
		defer expression.Delete()
		value := expression.Evaluate()
		runtime.SetFinalizer(value, nil)
		defer value.Delete()
		return !expression.HasError() && value.ToBool()
	}
}

func (a *shortcutAdapter) recoveryCommand(envelope shortcutUICommand) (bool, bool) {
	command := envelope.UICommand
	if !strings.HasPrefix(command.Action, "recovery-") {
		return false, false
	}
	switch command.Action {
	case "recovery-query":
		if a.recoveryInstanceCurrent == nil || !a.recoveryInstanceCurrent(envelope.SourceInstance) {
			return false, true
		}
		a.recoveryQuery = envelope.Query
		a.publish()
		return true, true
	case "recovery-exit":
		if envelope.SourceInstance == a.recoverySource {
			if a.operationCancel != nil {
				a.operationCancel()
			}
			a.recoverySource = ""
		}
		return true, true
	}
	if a.busy || a.value.Pending || a.recording || a.draining || a.value.RepairRequired ||
		a.recoveryInstanceCurrent == nil || !a.recoveryInstanceCurrent(envelope.SourceInstance) {
		return false, true
	}
	action := strings.TrimPrefix(command.Action, "recovery-")
	if action != "check" && action != "retry-all" && action != "skip-session" &&
		action != "disable" && action != "remove" {
		return false, true
	}
	eligible := false
	for _, problem := range a.value.Problems {
		if action == "retry-all" {
			eligible = eligible || problem.CanRetry
			continue
		}
		if sameHotkeyTarget(problem.Target, command.Target) &&
			a.sourceCurrent(command.Target, envelope.SourceGeneration, true) {
			eligible = action != "check" || problem.CanRetry
			break
		}
	}
	if !eligible {
		return false, true
	}
	a.recoverySource = envelope.SourceInstance
	a.recoverySourceGeneration = envelope.SourceGeneration
	command.Action = action
	if action == "remove" {
		a.recorderSource = envelope.SourceInstance
		a.operationContext, a.operationCancel = context.WithCancel(a.lifetimeContext)
		a.busy = true
		a.commands <- shortcutCommand{
			command: command, ctx: a.operationContext,
			sourceGeneration: envelope.SourceGeneration, title: a.targetTitle(command.Target), recovery: true,
		}
		a.publish()
		return true, true
	}
	accepted := a.submit(command)
	if !accepted {
		a.recoverySource = ""
	}
	return accepted, true
}

func confirmHotkeyRecoveryRetry(ctx context.Context, decisions *confirmation.Service) bool {
	ticket, err := decisions.Submit(ctx, confirmation.Request{
		Kind: confirmation.Warning, Title: "Retry system shortcuts?",
		Message: "The system may replace the whole shortcut session. " +
			"Working shortcuts may stop until setup finishes. " +
			"Cancelling setup may leave all shortcuts unavailable. Saved choices will stay unchanged.",
		ConfirmLabel: "Retry", CancelLabel: "Cancel", Source: "hotkey-recovery",
	})
	if err != nil {
		return false
	}
	select {
	case outcome := <-ticket.Result:
		return outcome == confirmation.Confirmed && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}
