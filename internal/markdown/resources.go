package markdown

import (
	"fmt"
	"html"
	"net/url"
)

// Resource identifies an already decoded image in the preview engine's private
// image provider. A token is not an attachment ID or an authorization credential.
type Resource struct {
	Token         string
	Width, Height int
}

// ResourceResolver resolves an attachment for the separately supplied owner.
// It must only look up preloaded resources: no IO or decoding during rendering.
type ResourceResolver func(ownerID, attachmentURI string) (Resource, bool)

// AttachmentURI reports whether raw names one attachment relation, not a file,
// network location, data URI, Qt resource, or global media object.
func AttachmentURI(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "attachment" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.Port() != "" || len(u.Host) != 36 {
		return false
	}
	for i, c := range u.Host {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// AnalyzeWithResources permits only owner-scoped preloaded attachment tokens.
// Missing, foreign, invalid or unavailable images remain escaped alt text.
// Dimensions fit the available width without enlarging small images.
func AnalyzeWithResources(source, ownerID string, width int, resolve ResourceResolver) Document {
	return AnalyzeWithResourcesAndCode(source, ownerID, width, resolve, nil)
}

// AnalyzeWithResourcesAndCode combines owner-scoped image lookup with shared code highlighting.
func AnalyzeWithResourcesAndCode(source, ownerID string, width int, resolve ResourceResolver,
	renderCode CodeRenderer,
) Document {
	if ownerID == "" || resolve == nil || width <= 0 {
		return AnalyzeWithCodeRenderer(source, renderCode)
	}
	return analyze(source, func(destination, alt string) string {
		fallback := html.EscapeString(alt)
		if !AttachmentURI(destination) {
			return fallback
		}
		resource, ok := resolve(ownerID, destination)
		if !ok || !validResource(resource) {
			return fallback
		}
		w := min(resource.Width, width)
		h := max(1, int(int64(resource.Height)*int64(w)/int64(resource.Width)))
		return fmt.Sprintf(`<img src="image://runix-markdown/%s" width="%d" height="%d" alt="%s">`,
			resource.Token, w, h, fallback)
	}, renderCode)
}

func validResource(resource Resource) bool {
	if resource.Token == "" || len(resource.Token) > 63 || resource.Width <= 0 || resource.Height <= 0 ||
		resource.Width > 32_000_000 || resource.Height > 32_000_000 ||
		int64(resource.Width)*int64(resource.Height) > 32_000_000 {
		return false
	}
	for _, c := range resource.Token {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
