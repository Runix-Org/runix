package translationlanguage

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

type LanguageSuite struct{ suite.Suite }

func TestLanguageSuite(t *testing.T) { suite.Run(t, new(LanguageSuite)) }

func (s *LanguageSuite) TestCapabilityDefinitionsRoundTripAndDefensiveCopies() {
	for provider := range providerSets {
		original := ForProvider(provider)
		definition := original.Definition()
		restored, err := NewCapabilities(definition)
		s.Require().NoError(err, provider)
		s.Len(restored.Sources, len(definition.SourceCodes))
		s.Len(restored.Targets, len(definition.TargetCodes))
		for _, id := range original.Sources {
			s.Equal(original.SourceCode(id), restored.SourceCode(id))
		}
		for _, id := range original.Targets {
			s.Equal(original.TargetCode(id), restored.TargetCode(id))
		}
		for wire, canonical := range definition.NormalizeSource {
			s.Equal(canonical, restored.NormalizeSource(wire))
		}
		for wire, canonical := range definition.NormalizeTarget {
			s.Equal(canonical, restored.NormalizeTarget(wire))
		}
	}
	google := ForProvider("google")
	google.Sources[0] = "mutated"
	s.True(ForProvider("google").SupportsSource("en"))
	clone := ForProvider("deepl").Clone()
	cloneDef := clone.Definition()
	cloneDef.SourceCodes["en"] = "mutated"
	s.Equal("en", clone.SourceCode("en"))
}

func (s *LanguageSuite) TestCapabilityDefinitionsRejectInvalidMappings() {
	base := ForProvider("google").Definition()
	cases := map[string]func(*Definition){
		"empty source":                 func(d *Definition) { d.SourceCodes = map[string]string{} },
		"unknown id":                   func(d *Definition) { d.SourceCodes["unknown"] = "wire" },
		"noncanonical id":              func(d *Definition) { d.SourceCodes["EN"] = "en" },
		"empty wire":                   func(d *Definition) { d.TargetCodes["en"] = " " },
		"invalid normalization":        func(d *Definition) { d.NormalizeTarget["en"] = "missing" },
		"invalid match":                func(d *Definition) { d.SourceMatches["en"] = "missing" },
		"invalid source wire identity": func(d *Definition) { d.SourceCodes["en"] = "ru" },
		"duplicate auto target":        func(d *Definition) { d.AutoTargets = append(d.AutoTargets, d.AutoTargets[0]) },
	}
	for name, mutate := range cases {
		s.Run(name, func() {
			definition := base
			definition.SourceCodes = copyStringMap(base.SourceCodes)
			definition.TargetCodes = copyStringMap(base.TargetCodes)
			definition.NormalizeSource = copyStringMap(base.NormalizeSource)
			definition.NormalizeTarget = copyStringMap(base.NormalizeTarget)
			definition.SourceMatches = copyStringMap(base.SourceMatches)
			definition.AutoTargets = append([]string(nil), base.AutoTargets...)
			mutate(&definition)
			_, err := NewCapabilities(definition)
			s.Error(err)
		})
	}
}

func copyStringMap(source map[string]string) map[string]string {
	copy := make(map[string]string, len(source))
	for key, value := range source {
		copy[key] = value
	}
	return copy
}

func (s *LanguageSuite) TestCanonicalCatalogAndAliases() {
	for input, expected := range map[string]string{
		"EN": "en", " en-US ": "en-us", "French": "fr", "日本語": "ja",
		"zh-Hans": "zh-hans", "zh-CN": "zh-hans", "zh-Hant": "zh-hant", "zh-TW": "zh-hant",
		"pt-BR": "pt-br", "pt-PT": "pt-pt", "auto": "", "und": "", "zz": "",
		"zz-ZZ": "", "en-XX": "",
	} {
		s.Run(input, func() { s.Equal(expected, Canonical(input)) })
	}
	language, ok := Lookup("fr")
	s.Require().True(ok)
	s.Equal("French", language.Name)
	s.NotEmpty(language.NativeName)
	for name, id := range map[string]string{
		"Hill Mari": "mrj", "Mari": "chm", "Sindarin": "sjn", "Emoji": "emj",
	} {
		language, ok := Lookup(name)
		s.Require().True(ok, name)
		s.Equal(id, language.ID)
	}
}

func (s *LanguageSuite) TestProviderSupportIsIndependentFromKnownLanguages() {
	deepl := ForProvider("deepl")
	s.True(deepl.SupportsSource("fr"))
	s.True(deepl.SupportsSource("ja"))
	s.True(deepl.SupportsTarget("en-GB"))
	s.True(deepl.SupportsTarget("pt-BR"))
	s.False(deepl.SupportsTarget("af"))
	known, ok := Lookup("af")
	s.True(ok)
	s.NotEmpty(known.Name)
	s.Equal("", deepl.TargetCode("af"))
}

func (s *LanguageSuite) TestWireMappingAndResponseNormalization() {
	deepl := ForProvider("deepl")
	s.Equal("en-US", deepl.TargetCode("en"))
	s.Equal("en-US", deepl.TargetCode("en-US"))
	s.Equal("en-GB", deepl.TargetCode("en-GB"))
	s.Equal("en-us", deepl.NormalizeTarget("en-US"))
	s.Equal("pt-br", deepl.NormalizeTarget("pt-BR"))
	s.Equal("en-US", deepl.SourceCode("en-US"))
	s.Equal("en-us", deepl.NormalizeSource("en-US"))
	s.Equal("pt-br", deepl.NormalizeSource("pt-BR"))
	s.False(deepl.SameLanguage("en", "en-US"))
	s.True(deepl.SupportsPair("en-US", "en-GB"))
	s.True(deepl.MatchesSource("en", "en-US"))
	s.True(deepl.MatchesSource("en-US", "en-US"))
	s.False(deepl.MatchesSource("en-US", "en-GB"))

	yandex := ForProvider("yandex")
	s.True(yandex.SupportsTarget("Emoji"))
	s.Equal("emj", yandex.TargetCode("Emoji"))
	s.True(yandex.SupportsTarget("Hill Mari"))
	s.Equal("zh-CN", yandex.TargetCode("zh-Hans"))
	s.Equal("zh-CN", yandex.TargetCode("zh"))
	s.Equal("zh-hans", yandex.NormalizeSource("zh"))
	s.Equal("zh-hans", yandex.NormalizeTarget("zh"))
	s.True(yandex.SameLanguage("zh-Hans", "zh"))
	s.Equal("zh-TW", ForProvider("google").TargetCode("zh-Hant"))
	s.Equal("jw", ForProvider("google").SourceCode("jv"))
	s.Equal("tl", ForProvider("google").TargetCode("fil"))
	s.True(ForProvider("google").SupportsPair("zh-Hans", "zh-Hant"))
	s.Equal("pt-PT", yandex.TargetCode("pt-PT"))
	s.Equal("pt-pt", yandex.NormalizeSource("pt"))
	s.Equal("pt", yandex.NormalizeTarget("pt"))
	s.Equal("pt-br", yandex.NormalizeTarget("pt-BR"))
	s.True(yandex.SameLanguage("pt", "pt-BR"))
	s.True(yandex.MatchesSource("pt", "pt-BR"))
	s.False(yandex.SupportsPair("pt", "pt-BR"))
	s.False(yandex.SupportsTarget("zh-Hant"))
	s.False(yandex.SameLanguage("zh-Hans", "zh-Hant"))
}

func (s *LanguageSuite) TestAutoAndPairCapabilities() {
	google := ForProvider("google")
	s.True(google.SupportsAutoDetectTo("ja"))
	s.False(google.SupportsAutoDetectTo("zz"))
	s.False(google.SupportsSource("auto"))
	s.False(google.SupportsPair("auto", "fr"))
	s.True(google.SupportsPair("fr", "ja"))
	s.False(google.SupportsPair("fr", "fr"))
	s.False(google.SupportsPair("fr", "zz"))

	bing := ForProvider("microsoft")
	s.True(bing.SupportsPair("zh-Hans", "pt-PT"))
	s.False(bing.SupportsPair("en", "en"))
	s.False(ForProvider("unknown").SupportsAutoDetectTo("en"))
}
