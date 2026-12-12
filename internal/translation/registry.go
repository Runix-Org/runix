package translation

import "runix/internal/translationlanguage"

var builtinCapabilities = map[string]translationlanguage.Capabilities{
	"yandex":    translationlanguage.ForProvider("yandex"),
	"google":    translationlanguage.ForProvider("google"),
	"microsoft": translationlanguage.ForProvider("microsoft"),
	"deepl":     translationlanguage.ForProvider("deepl"),
}

// Providers returns admission metadata and adapter-specific static language capabilities,
// not a live health check or service permission.
func Providers() []Provider {
	providers := builtinProviders()
	for i := range providers {
		providers[i].Capabilities = providers[i].Capabilities.Clone()
	}
	return providers
}

func builtinProviders() []Provider {
	providers := []Provider{
		{
			ID: "yandex", Name: "Yandex", Admitted: true,
			Capabilities:  builtinCapabilities["yandex"],
			MaxCodePoints: 5000, MaxBytes: 10000,
			Recipients: []string{"translate.yandex.net"}, Route: RouteDirect,
			Experimental: true, Cloud: true,
			TermsURL:   "https://yandex.com/legal/translate_termsofuse/en/",
			PrivacyURL: "https://yandex.com/legal/confidential/",
		},
		{
			ID: "google", Name: "Google", Admitted: true,
			Capabilities:  builtinCapabilities["google"],
			MaxCodePoints: 5000, MaxBytes: 5000,
			Recipients: []string{"translate.googleapis.com"}, Route: RouteDirect,
			Experimental: true, Cloud: true,
			TermsURL: "https://policies.google.com/terms", PrivacyURL: "https://policies.google.com/privacy",
		},
		{
			ID: "deepl", Name: "DeepL", Admitted: true,
			Capabilities:  builtinCapabilities["deepl"],
			MaxCodePoints: 5000, MaxBytes: 20000, MaxUTF16Units: 1500,
			Recipients: []string{"oneshot-free.www.deepl.com", "itunes.apple.com"}, Route: RouteGlobal,
			Experimental: true, Cloud: true,
			TermsURL: "https://www.deepl.com/en/terms-of-use", PrivacyURL: "https://www.deepl.com/en/privacy",
		},
		{
			ID: "microsoft", Name: "Bing / Microsoft", Admitted: true,
			Capabilities:  builtinCapabilities["microsoft"],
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
	if source == "auto" {
		return provider.Capabilities.SupportsAutoDetectTo(target)
	}
	return provider.Capabilities.SupportsPair(source, target)
}
