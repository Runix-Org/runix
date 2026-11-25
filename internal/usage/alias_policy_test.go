package usage

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type AliasPolicySuite struct{ suite.Suite }

func TestAliasPolicySuite(t *testing.T) { suite.Run(t, new(AliasPolicySuite)) }

func (s *AliasPolicySuite) TestValidScriptsAndNormalization() {
	cases := []struct {
		name, input, text, key string
	}{
		{"single letter", "A", "a", "a"},
		{"Cyrillic", "ПРИВЕТ", "привет", "привет"},
		{"multiword", "  Hello   World  ", "hello world", "hello world"},
		{"composed", "École", "école", "école"},
		{"decomposed", "E\u0301cole", "école", "école"},
		{"Greek sigma lowercase and fold", "ΟΣ", "ος", "οσ"},
		{"sharp s expansion", "Straße", "straße", "strasse"},
		{"letter mark", "a\u0301", "á", "á"},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			alias, err := NormalizeAlias(tc.input)
			s.Require().NoError(err)
			s.Equal(tc.text, alias.Text)
			s.Equal(tc.key, alias.Key)
		})
	}
}

func (s *AliasPolicySuite) TestQueriesUseSameNormalizationWithoutMutation() {
	input := "  Straße  "
	alias, ok := NormalizeAliasQuery(input)
	s.True(ok)
	s.Equal("straße", alias.Text)
	s.Equal("strasse", alias.Key)
	s.Equal("  Straße  ", input)
	invalid, ok := NormalizeAliasQuery("a\tb")
	s.False(ok)
	s.Empty(invalid)
}

func (s *AliasPolicySuite) TestLengthCountsNormalizedTextNotFoldExpansion() {
	accepted := strings.Repeat("a", MaxAliasCodePoints)
	alias, err := NormalizeAlias(accepted)
	s.Require().NoError(err)
	s.Len([]rune(alias.Text), MaxAliasCodePoints)
	_, err = NormalizeAlias(accepted + "a")
	s.Error(err)
	foldExpanded := strings.Repeat("ß", MaxAliasCodePoints)
	alias, err = NormalizeAlias(foldExpanded)
	s.Require().NoError(err)
	s.Len([]rune(alias.Text), MaxAliasCodePoints)
	s.Len([]rune(alias.Key), MaxAliasCodePoints*2)
	lowerExpanded := strings.Repeat("a", MaxAliasCodePoints-2) + "İ"
	alias, err = NormalizeAlias(lowerExpanded)
	s.Require().NoError(err)
	s.Len([]rune(alias.Text), MaxAliasCodePoints)
	_, err = NormalizeAlias(strings.Repeat("a", MaxAliasCodePoints-1) + "İ")
	s.Error(err)
}

func (s *AliasPolicySuite) TestRejectsInvalidCharactersAndBoundaries() {
	invalid := []struct {
		name, input string
	}{
		{"empty", "   "},
		{"tab", "a\tb"},
		{"newline", "a\nb"},
		{"nonbreaking space", "a\u00a0b"},
		{"punctuation", "a-b"},
		{"symbol", "a+b"},
		{"leading mark", "\u0301a"},
		{"mark after digit", "1\u0301"},
		{"mark after space", "a \u0301b"},
		{"letter filler", "a\u115fb"},
		{"Hangul filler", "\u3164"},
		{"zero width joiner", "a\u200db"},
		{"format at edge", "\u2060a"},
		{"invalid UTF-8", string([]byte{0xff})},
	}
	for _, tc := range invalid {
		s.Run(tc.name, func() {
			_, err := NormalizeAlias(tc.input)
			s.Error(err)
			_, ok := NormalizeAliasQuery(tc.input)
			s.False(ok)
		})
	}
}

func (s *AliasPolicySuite) TestCanonicalEquivalentAndNoOpNormalization() {
	first, err := NormalizeAlias("CAFÉ")
	s.Require().NoError(err)
	second, err := NormalizeAlias("cafe\u0301")
	s.Require().NoError(err)
	s.Equal(first.Key, second.Key)
	s.Equal(first, second)
}
