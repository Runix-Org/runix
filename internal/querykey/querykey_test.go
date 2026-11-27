package querykey

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/suite"
)

type QueryKeySuite struct{ suite.Suite }

func TestQueryKeySuite(t *testing.T) { suite.Run(t, new(QueryKeySuite)) }

func (s *QueryKeySuite) TestPrepareNormalizationAndExactness() {
	a, ok := Prepare("  CAFÉ\tApp ")
	s.Require().True(ok)
	b, ok := Prepare("cafe\u0301 app")
	s.Require().True(ok)
	s.Equal(a, b)
	other, ok := Prepare("café app next")
	s.Require().True(ok)
	s.NotEqual(a, other)
	ordered, ok := Prepare("app café")
	s.Require().True(ok)
	s.NotEqual(a, ordered)
	repeated, ok := Prepare("café app app")
	s.Require().True(ok)
	s.NotEqual(a, repeated)
	punctuation, ok := Prepare("café-app")
	s.Require().True(ok)
	punctuationSpace, ok := Prepare("café app")
	s.Require().True(ok)
	s.NotEqual(punctuation, punctuationSpace)
}

func (s *QueryKeySuite) TestPrepareRuneBoundaryAndInvalidUTF8() {
	_, ok := Prepare(strings.Repeat("a", 128))
	s.True(ok)
	_, ok = Prepare(strings.Repeat("a", 129))
	s.False(ok)
	_, ok = Prepare(strings.Repeat("é", 128))
	s.True(ok)
	_, ok = Prepare(strings.Repeat("é", 129))
	s.False(ok)
	_, ok = Prepare(" \t\n ")
	s.False(ok)
	invalid := string([]byte{0xff})
	s.False(utf8.ValidString(invalid))
	_, ok = Prepare(invalid)
	s.False(ok)
}

func (s *QueryKeySuite) TestKeyValidity() {
	key, ok := Prepare("query")
	s.Require().True(ok)
	s.True(key.Valid())
	s.False((Key{}).Valid())
}
