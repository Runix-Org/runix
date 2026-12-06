package localeformat

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/formattinglocale"
)

type LocaleFormatSuite struct{ suite.Suite }

func TestLocaleFormatSuite(t *testing.T) { suite.Run(t, new(LocaleFormatSuite)) }
func (s *LocaleFormatSuite) TestCatalogUsesDistinctSupportedRegions() {
	catalog := Catalog()
	choices := catalog.Choices()
	codes := make(map[string]struct{}, len(choices))
	for _, choice := range choices {
		if _, exists := codes[choice.Code]; exists {
			s.Fail("duplicate locale", choice.Code)
		}
		codes[choice.Code] = struct{}{}
	}
	s.Contains(codes, "en-US")
	s.Contains(codes, "en-GB")
	s.Equal("system", choices[0].Code)
}

func (s *LocaleFormatSuite) TestRegionalDateNumberAndZonePrecision() {
	s.Equal("HH:mm AP", clockPatternWithoutSeconds("HH:mm:ss AP"))
	s.Equal("HH:mm", clockPatternWithoutSeconds("HH:mm"))
	us := New(formattinglocale.Policy{Time: "en-US", Numeric: "en-US", Monetary: "en-US"})
	defer us.Close()
	uk := New(formattinglocale.Policy{Time: "en-GB", Numeric: "en-GB", Monetary: "en-GB"})
	defer uk.Close()
	value := time.Date(2031, time.February, 3, 16, 5, 7, 0, time.FixedZone("test", 5*3600+30*60))
	s.NotEqual(us.Date(value), uk.Date(value))
	s.Contains(us.DateTime(value, true), "2031")
	s.Contains(us.DateTime(value, true), "07")
	s.Contains(us.DateTime(value, true), "UTC+05:30")
	s.Regexp(`4:05:07\p{Zs}+(?i:pm) UTC\+05:30$`, us.DateTime(value, true))
	s.True(strings.HasSuffix(uk.DateTime(value, true), "16:05:07 UTC+05:30"))
	s.Contains(us.DateTime(value, false), "UTC+05:30")
	s.NotContains(us.CompactDateTime(value), "UTC")
	s.NotContains(us.CompactDateTime(value), "07")
	s.Contains(us.CompactDateTime(value), "2031")
	s.Contains(uk.CompactDateTime(value), "2031")
	s.NotContains(uk.CompactDateTime(value), "UTC")
	de := New(formattinglocale.Policy{Time: "de-DE", Numeric: "de-DE", Monetary: "de-DE"})
	defer de.Close()
	s.Contains(de.Number(1234.5, 2), ",")
	parsed, err := de.ParseNumber(de.Number(1234.5, 2))
	s.Require().NoError(err)
	s.InDelta(1234.5, parsed, 0.001)
	decimal, separator, zero := de.NumericSymbols()
	s.Equal(",", decimal)
	s.Equal(";", separator)
	s.NotEmpty(zero)
	ru := New(formattinglocale.Policy{Time: "ru-RU", Numeric: "ru-RU", Monetary: "ru-RU"})
	defer ru.Close()
	s.True(strings.Contains(ru.Date(value), "фев"))
	arabic := New(formattinglocale.Policy{Time: "ar-EG", Numeric: "ar-EG", Monetary: "ar-EG"})
	defer arabic.Close()
	_, _, zero = arabic.NumericSymbols()
	s.NotEqual("0", zero)
	s.NotEqual("123", arabic.Integer(123))
}
