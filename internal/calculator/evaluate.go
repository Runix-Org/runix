package calculator

/*
#include <stdlib.h>
#include "loader.h"
*/
import "C"

import (
	"context"
	"strings"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"
)

// Outcome distinguishes expression failures from cancellation and runtime failure.
type Outcome string

const (
	Success            Outcome = "success"
	Invalid            Outcome = "invalid"
	Unsafe             Outcome = "unsafe"
	TimedOut           Outcome = "timeout"
	Cancelled          Outcome = "cancelled"
	InputLimit         Outcome = "input-limit"
	OutputLimit        Outcome = "output-limit"
	Unavailable        Outcome = "unavailable"
	InternalFailure    Outcome = "internal-failure"
	MaxInputCodePoints         = 4096
	MaxResultBytes             = 8192
)

// Diagnostic preserves native category, stage and severity (0 info, 1 warning, 2 error).
// Negative category values identify runix policy/resource errors.
type Diagnostic struct {
	Message  string
	Category int
	Stage    int
	Severity int
}

// CurrencySource identifies the native rate source and the loaded data timestamp.
// A zero timestamp means the library has no date for that source.
type CurrencySource struct {
	Index     int
	Timestamp int64
}

// Result contains owned plain text, never a native object. CopyAnswer has exactly
// the displayed precision. Syntax retains native evidence before simplification.
type Result struct {
	Input           string
	PreparedInput   string
	Expression      string
	Answer          string
	CopyAnswer      string
	Approximate     bool
	Outcome         Outcome
	Diagnostics     []Diagnostic
	CurrencyUsed    bool
	CurrencySources []CurrencySource
	Syntax          Syntax
}

var evaluationSequence atomic.Uint64

// Evaluate serializes native work, including parse and formatting, under a 150 ms
// cooperative budget. Cancellation joins the native call before returning. Waiting
// callers check ctx before entering native code; no request queue is created here.
func (r *Runtime) Evaluate(ctx context.Context, input string) Result {
	return r.evaluatePrepared(ctx, PrepareQuery(input))
}

func (r *Runtime) evaluatePrepared(ctx context.Context, query PreparedQuery) Result {
	input := query.Engine
	result := Result{Input: query.Original, PreparedInput: input}
	if !utf8.ValidString(input) || strings.IndexByte(input, 0) >= 0 {
		result.Outcome = Invalid
		result.Diagnostics = []Diagnostic{{
			Message: "Use valid UTF-8 text without null characters.", Category: -1, Severity: 2,
		}}
		return result
	}
	if utf8.RuneCountInString(input) > MaxInputCodePoints {
		result.Outcome = InputLimit
		result.Diagnostics = []Diagnostic{{Message: "Use at most 4,096 characters.", Category: -1, Severity: 2}}
		return result
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() != nil {
		result.Outcome = Cancelled
		return result
	}
	if r.module == nil && r.probeLocked().Status != Available {
		result.Outcome = Unavailable
		result.Diagnostics = []Diagnostic{{Message: r.state.Detail, Category: -2, Severity: 2}}
		return result
	}

	token := C.uint64_t(evaluationSequence.Add(1))
	text := C.CString(input)
	defer C.free(unsafe.Pointer(text))
	C.runix_loader_begin(r.module, token)
	var done, joined chan struct{}
	if contextDone := ctx.Done(); contextDone != nil {
		done, joined = make(chan struct{}), make(chan struct{})
		go func() {
			defer close(joined)
			select {
			case <-contextDone:
				C.runix_loader_cancel(r.module, token)
			case <-done:
			}
		}()
	}
	var native C.runix_calculator_result
	C.runix_loader_evaluate(r.module, token, text, &native)
	if done != nil {
		close(done)
		<-joined
	}
	defer C.runix_loader_result_release(r.module, &native)

	outcomes := [...]Outcome{
		Success, Invalid, Unsafe, TimedOut, Cancelled,
		InputLimit, OutputLimit, Unavailable, InternalFailure,
	}
	result.Outcome = InternalFailure
	if int(native.outcome) >= 0 && int(native.outcome) < len(outcomes) {
		result.Outcome = outcomes[native.outcome]
	}
	result.Expression = C.GoString(native.expression)
	result.Answer = C.GoString(native.answer)
	result.CopyAnswer = result.Answer
	result.Approximate = native.approximate != 0
	result.CurrencyUsed = native.currency_used != 0
	flags := native.syntax
	result.Syntax = Syntax{
		Operation: flags&C.RUNIX_SYNTAX_OPERATION != 0, Function: flags&C.RUNIX_SYNTAX_FUNCTION != 0,
		Conversion: flags&C.RUNIX_SYNTAX_CONVERSION != 0, Vector: flags&C.RUNIX_SYNTAX_VECTOR != 0,
		UnknownWord: flags&C.RUNIX_SYNTAX_UNKNOWN_WORD != 0, Incomplete: flags&C.RUNIX_SYNTAX_INCOMPLETE != 0,
		Repaired: flags&C.RUNIX_SYNTAX_REPAIRED != 0, Currency: flags&C.RUNIX_SYNTAX_CURRENCY != 0,
		MissingRates: flags&C.RUNIX_SYNTAX_MISSING_RATES != 0,
	}
	if native.diagnostic_count != 0 {
		result.Diagnostics = make([]Diagnostic, int(native.diagnostic_count))
		for index, diagnostic := range unsafe.Slice(native.diagnostics, len(result.Diagnostics)) {
			result.Diagnostics[index] = Diagnostic{
				Message: C.GoString(diagnostic.message), Category: int(diagnostic.category),
				Stage: int(diagnostic.stage), Severity: int(diagnostic.severity),
			}
		}
	}
	if native.source_count != 0 {
		result.CurrencySources = make([]CurrencySource, int(native.source_count))
		for index, source := range unsafe.Slice(native.sources, len(result.CurrencySources)) {
			result.CurrencySources[index] = CurrencySource{Index: int(source.index), Timestamp: int64(source.timestamp)}
		}
	}
	return result
}
