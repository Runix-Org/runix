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
			Experimental: true, Cloud: true, NoticeVersion: "yandex-private-direct-v1",
			TermsURL:   "https://yandex.com/legal/translate_termsofuse/en/",
			PrivacyURL: "https://yandex.com/legal/confidential/",
		},
		{
			ID: "google", Name: "Google", UnavailableReason: "This provider returned a rate limit error.",
			MaxCodePoints: 5000, MaxBytes: 5000,
			Recipients: []string{"translate.googleapis.com"}, Route: RouteDirect,
			Experimental: true, Cloud: true, NoticeVersion: "google-private-direct-v1",
			TermsURL: "https://policies.google.com/terms", PrivacyURL: "https://policies.google.com/privacy",
		},
		{
			ID: "deepl", Name: "DeepL", UnavailableReason: "This provider did not return valid translations.",
			MaxCodePoints: 5000, MaxBytes: 5000,
			Recipients: []string{"www2.deepl.com"}, Route: RouteApplication,
			Experimental: true, Cloud: true, NoticeVersion: "deepl-private-application-v1",
			TermsURL: "https://www.deepl.com/en/terms-of-use", PrivacyURL: "https://www.deepl.com/en/privacy",
		},
		{
			ID: "microsoft", Name: "Bing / Microsoft", Admitted: true,
			Pairs:         []Pair{{"en", "ru"}, {"ru", "en"}, {"auto", "ru"}, {"auto", "en"}},
			MaxCodePoints: 1000, MaxBytes: 1000,
			Recipients: []string{"www.bing.com"}, Route: RouteApplication,
			Experimental: true, Cloud: true, NoticeVersion: "microsoft-private-application-v1",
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
