package frecency

import (
	"database/sql"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type FrecencySuite struct{ suite.Suite }

func TestFrecencySuite(t *testing.T) { suite.Run(t, new(FrecencySuite)) }

func (s *FrecencySuite) TestDecayAndFutureReference() {
	value := Value{Score: 8, ReferenceMS: 100}
	s.InDelta(4, Effective(value, 100+HalfLife.Milliseconds()), 1e-12)
	s.Equal(8.0, Effective(value, 99))
}

func (s *FrecencySuite) TestOutOfOrderAndEpochEvents() {
	first := Add(Value{ReferenceMS: -10}, -10)
	s.Equal(Value{Score: 1, ReferenceMS: -10}, first)
	second := Add(first, 0)
	third := Add(second, -20)
	s.Equal(int64(0), third.ReferenceMS)
	want := 1 + math.Exp2(-10/float64(HalfLife.Milliseconds())) + math.Exp2(-20/float64(HalfLife.Milliseconds()))
	s.InDelta(want, third.Score, 1e-12)
	reset := Add(Value{Score: 0, ReferenceMS: 50}, -20)
	s.Equal(int64(50), reset.ReferenceMS)
	s.InDelta(math.Exp2(-70/float64(HalfLife.Milliseconds())), reset.Score, 1e-12)
}

func (s *FrecencySuite) TestMergeAndOneTimeSeed() {
	a := Value{Score: 2, ReferenceMS: 0}
	b := Value{Score: 3, ReferenceMS: HalfLife.Milliseconds()}
	merged := Merge(a, b)
	s.Equal(b.ReferenceMS, merged.ReferenceMS)
	s.InDelta(4, merged.Score, 1e-12)
	seed := Seed(15, sql.NullInt64{Int64: 0, Valid: true}, HalfLife.Milliseconds())
	s.InDelta(2, seed.Score, 1e-12)
	s.Equal(HalfLife.Milliseconds(), seed.ReferenceMS)
	unknown := Seed(15, sql.NullInt64{}, 99)
	s.Equal(Value{ReferenceMS: 99}, unknown)
	s.True(HalfLife > 24*time.Hour)
}
