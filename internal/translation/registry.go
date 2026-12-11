package translation

// Providers returns admission metadata, not a live health check. Only observed language pairs
// are selectable; upstream static language catalogs are not evidence of endpoint support.
func Providers() []Provider {
	providers := []Provider{
		{
			ID: "yandex", Name: "Yandex", Admitted: true,
			Pairs:         []Pair{{"en", "ru"}, {"ru", "en"}, {"auto", "ru"}, {"auto", "en"}},
			MaxCodePoints: 5000, MaxBytes: 10000,
			Recipients: []string{"translate.yandex.net"}, Route: RouteDirect,
			Experimental: true, Cloud: true,
			TermsURL:   "https://yandex.com/legal/translate_termsofuse/en/",
			PrivacyURL: "https://yandex.com/legal/confidential/",
		},
		{
			ID: "google", Name: "Google", Admitted: true,
			Pairs:         []Pair{{"en", "ru"}, {"ru", "en"}, {"auto", "ru"}, {"auto", "en"}},
			MaxCodePoints: 5000, MaxBytes: 5000,
			Recipients: []string{"translate.googleapis.com"}, Route: RouteDirect,
			Experimental: true, Cloud: true,
			TermsURL: "https://policies.google.com/terms", PrivacyURL: "https://policies.google.com/privacy",
		},
		{
			ID: "deepl", Name: "DeepL", Admitted: true,
			Pairs:         []Pair{{"en", "ru"}, {"ru", "en"}, {"auto", "ru"}, {"auto", "en"}},
			MaxCodePoints: 5000, MaxBytes: 20000, MaxUTF16Units: 1500,
			Recipients: []string{"oneshot-free.www.deepl.com", "itunes.apple.com"}, Route: RouteProxy,
			Experimental: true, Cloud: true,
			TermsURL: "https://www.deepl.com/en/terms-of-use", PrivacyURL: "https://www.deepl.com/en/privacy",
		},
		{
			ID: "microsoft", Name: "Bing / Microsoft", Admitted: true,
			Pairs:         []Pair{{"en", "ru"}, {"ru", "en"}, {"auto", "ru"}, {"auto", "en"}},
			MaxCodePoints: 1000, MaxBytes: 1000,
			Recipients: []string{"www.bing.com"}, Route: RouteDirect,
			Experimental: true, Cloud: true,
			TermsURL:   "https://www.microsoft.com/en-us/servicesagreement",
			PrivacyURL: "https://privacy.microsoft.com/en-us/privacystatement",
		},
	}
	return providers
}

func supports(provider Provider, source, target string) bool {
	for _, pair := range provider.Pairs {
		if pair.Source == source && pair.Target == target {
			return true
		}
	}
	return false
}
