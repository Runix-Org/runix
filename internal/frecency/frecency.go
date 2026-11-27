// Package frecency provides time-decayed launch usage values.
package frecency

import (
	"database/sql"
	"math"
	"time"
)

const HalfLife = 14 * 24 * time.Hour

// Value stores a decayed score and the Unix millisecond time at which it is referenced.
type Value struct {
	Score       float64
	ReferenceMS int64
}

func Effective(value Value, nowMS int64) float64 {
	if nowMS <= value.ReferenceMS {
		return value.Score
	}
	elapsed := float64(nowMS) - float64(value.ReferenceMS)
	return value.Score * math.Exp2(-elapsed/float64(HalfLife.Milliseconds()))
}

// Add adds an event's contribution at the maximum of its timestamp and existing reference.
func Add(value Value, eventMS int64) Value {
	ref := value.ReferenceMS
	if eventMS > ref {
		ref = eventMS
	}
	value.Score = Effective(value, ref) + Effective(Value{Score: 1, ReferenceMS: eventMS}, ref)
	value.ReferenceMS = ref
	return value
}

func Merge(a, b Value) Value {
	ref := a.ReferenceMS
	if b.ReferenceMS > ref {
		ref = b.ReferenceMS
	}
	return Value{Score: Effective(a, ref) + Effective(b, ref), ReferenceMS: ref}
}

// Seed returns a conservative one-time estimate from a count and known latest success.
func Seed(count int64, last sql.NullInt64, nowMS int64) Value {
	if count <= 0 || !last.Valid {
		return Value{ReferenceMS: nowMS}
	}
	base := math.Min(4, math.Log2(1+float64(count)))
	return Value{Score: Effective(Value{Score: base, ReferenceMS: last.Int64}, nowMS), ReferenceMS: nowMS}
}
