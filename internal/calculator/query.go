package calculator

import (
	"context"
	"strings"
)

// PreparedQuery keeps exact user text separate from native engine input.
// Preparation currently uses native syntax only: no translation or normalization.
type PreparedQuery struct {
	Original string
	Engine   string
}

func PrepareQuery(input string) PreparedQuery {
	return PreparedQuery{Original: input, Engine: input}
}

// Syntax is bounded native parse evidence, collected before simplification.
// UnknownWord excludes single-symbol variables, which remain valid algebra.
type Syntax struct {
	Operation    bool
	Function     bool
	Conversion   bool
	Vector       bool
	UnknownWord  bool
	Incomplete   bool
	Repaired     bool
	Currency     bool
	MissingRates bool
}

type IntentReason string

const (
	IntentEligible       IntentReason = "eligible"
	IntentEmpty          IntentReason = "empty"
	IntentSearch         IntentReason = "search-text"
	IntentIncomplete     IntentReason = "incomplete"
	IntentRepaired       IntentReason = "repaired-input"
	IntentDiagnostic     IntentReason = "native-diagnostic"
	IntentCurrencyAbsent IntentReason = "currency-unavailable"
)

// QueryResult has no copyable answer unless its current input is eligible.
// Failure reasons otherwise use the engine Outcome's machine-readable value.
type QueryResult struct {
	Result
	Reason IntentReason
}

// EvaluateQuery prepares, evaluates and classifies one input. It has no product
// notifications, persistent state, scheduling or previous-result fallback.
func (r *Runtime) EvaluateQuery(ctx context.Context, input string) QueryResult {
	query := PrepareQuery(input)
	if strings.TrimSpace(query.Engine) == "" {
		return QueryResult{
			Result: Result{Input: query.Original, PreparedInput: query.Engine, Outcome: Invalid},
			Reason: IntentEmpty,
		}
	}
	result := r.evaluatePrepared(ctx, query)
	reason := classifyIntent(result)
	if reason != IntentEligible {
		result.Answer = ""
		result.CopyAnswer = ""
	}
	if reason == IntentCurrencyAbsent {
		result.Outcome = Unavailable
	}
	return QueryResult{Result: result, Reason: reason}
}

func classifyIntent(result Result) IntentReason {
	if result.Syntax.Currency && result.Syntax.MissingRates &&
		(result.Outcome == Success || result.Outcome == Invalid) {
		return IntentCurrencyAbsent
	}
	if result.Outcome != Success {
		return IntentReason(result.Outcome)
	}
	syntax := result.Syntax
	if syntax.Incomplete {
		return IntentIncomplete
	}
	if syntax.Repaired {
		return IntentRepaired
	}
	if syntax.UnknownWord {
		return IntentSearch
	}
	if !syntax.Operation && !syntax.Function && !syntax.Conversion && !syntax.Vector {
		return IntentSearch
	}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Severity >= 1 {
			return IntentDiagnostic
		}
	}
	return IntentEligible
}
