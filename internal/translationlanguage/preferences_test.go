package translationlanguage

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/suite"
)

type PreferencesSuite struct{ suite.Suite }

func TestPreferencesSuite(t *testing.T) { suite.Run(t, new(PreferencesSuite)) }

func (s *PreferencesSuite) TestEnvironmentLocalePrecedenceAndSuppression() {
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"empty", nil, []string{"en"}},
		{"missing message locale", map[string]string{"LANGUAGE": "ru"}, []string{"en"}},
		{"C", map[string]string{"LANGUAGE": "ru", "LANG": "C"}, []string{"en"}},
		{"POSIX", map[string]string{"LANGUAGE": "ru", "LC_MESSAGES": "POSIX", "LANG": "fr"}, []string{"en"}},
		{"C UTF8", map[string]string{"LANGUAGE": "ru", "LC_ALL": "C.UTF-8", "LANG": "nl"}, []string{"en"}},
		{
			"ordered",
			map[string]string{"LANGUAGE": "zz:ru_RU:fr:ru", "LANG": "de_DE.UTF-8"},
			[]string{"ru", "fr", "de"},
		},
		{"messages", map[string]string{"LC_MESSAGES": "fr_FR.UTF-8", "LANG": "de_DE"}, []string{"fr", "en"}},
		{"all", map[string]string{"LC_ALL": "ja_JP", "LC_MESSAGES": "fr", "LANG": "de"}, []string{"ja", "en"}},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			s.Equal(tc.want, ResolveEnvironment(func(key string) string { return tc.env[key] }))
		})
	}
}

func (s *PreferencesSuite) TestLocaleNormalizationPreservesVariantsAndDeduplicates() {
	s.Equal([]string{"zh-hans", "zh-hant", "sr-latn", "sr-cyrl", "pt-br", "he"}, ResolvePreferences([]string{
		"zh_CN.UTF-8", "zh-Hans", "zh_HK", "sr_RS.UTF-8@latin", "sr-Cyrl-RS", "pt_BR", "iw_IL", "he",
	}))
	s.Equal([]string{"en"}, ResolvePreferences([]string{"C", "C.UTF-8", "POSIX", "unknown", "xx_YY", "de@unknown"}))
	s.Equal([]string{"ru", "en"}, ResolvePreferences([]string{"ru"}))
	s.Equal([]string{"en"}, ResolvePreferences([]string{"en"}))
	s.Equal([]string{"en-gb"}, ResolvePreferences([]string{"en_GB"}))
}

func (s *PreferencesSuite) TestValidationAndWholeListOperations() {
	for _, invalid := range [][]string{nil, {}, {"en", "en"}, {"auto"}, {"automatic"}, {"system"}, {"zz"}, {"EN"}} {
		s.Error(ValidatePreferences(invalid))
	}
	s.NoError(ValidatePreferences([]string{"ru"}))
	original := []string{"ru", "en", "nl"}
	added, err := AddPreference(original, "French")
	s.Require().NoError(err)
	s.Equal([]string{"ru", "en", "nl", "fr"}, added)
	moved, err := MovePreference(original, "nl", 0)
	s.Require().NoError(err)
	s.Equal([]string{"nl", "ru", "en"}, moved)
	moved, err = MovePreference(original, "ru", 1)
	s.Require().NoError(err)
	s.Equal([]string{"en", "ru", "nl"}, moved)
	removed, err := RemovePreference(original, "en")
	s.Require().NoError(err)
	s.Equal([]string{"ru", "nl"}, removed)
	added[0], removed[0], moved[0] = "de", "de", "de"
	s.Equal([]string{"ru", "en", "nl"}, original)
	_, err = AddPreference(original, "Russian")
	s.Error(err)
	_, err = RemovePreference([]string{"ru"}, "ru")
	s.Error(err)
	_, err = MovePreference(original, "nl", 3)
	s.Error(err)
}

func (s *PreferencesSuite) TestDirectionResolverUsesEntireOrderedList() {
	caps := ForProvider("google")
	prefs := []string{"ru", "en", "nl", "de"}
	before := slices.Clone(prefs)
	for _, tc := range []struct{ source, manual, want string }{
		{"en", "", "ru"},
		{"zh-hans", "", "ru"},
		{"ru", "", "en"},
		{"", "", "ru"},
		{"de", "fr", "fr"},
		{"fr", "de", "de"},
		{"", "fr", "fr"},
		{"ru", "ru", ""},
	} {
		s.Equal(Resolution{Target: tc.want, Found: tc.want != ""}, ResolveTarget(prefs, caps, tc.source, tc.manual))
	}
	s.Equal(before, prefs)
}

func (s *PreferencesSuite) TestAsymmetricCatalogAndRestrictedDetection() {
	caps, err := NewCapabilities(Definition{
		SourceCodes: map[string]string{"ru": "ru", "fr": "fr"},
		TargetCodes: map[string]string{"ru": "ru", "nl": "nl", "de": "de"}, AutoTargets: []string{"de"},
	})
	s.Require().NoError(err)
	prefs := []string{"ru", "en", "nl", "de"}
	s.Equal(Resolution{"nl", true}, ResolveTarget(prefs, caps, "ru", ""))
	s.Equal(Resolution{"de", true}, ResolveTarget(prefs, caps, "", ""))
	s.Equal(Resolution{"nl", true}, ResolveTarget([]string{"en", "nl"}, caps, "fr", ""))
	s.Equal(Resolution{}, ResolveTarget([]string{"ru"}, caps, "ru", ""))
	s.Equal(Resolution{}, ResolveTarget(prefs, caps, "fr", "en"))
	s.Equal(Resolution{}, ResolveTarget([]string{"en", "nl"}, caps, "", ""))
	s.Equal(Resolution{}, ResolveTarget([]string{"pt-br"}, ForProvider("yandex"), "pt-pt", "pt-pt"))
}
