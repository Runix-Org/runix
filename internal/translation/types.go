// Package translation owns Qt-free translation operations and product policy.
package translation

import (
	"context"
	"time"

	"runix/internal/translationlanguage"
)

type Route string

const (
	RouteDirect Route = "direct"
	RouteProxy  Route = "proxy"
	RouteGlobal Route = "global"
)

type Provider struct {
	ID, Name                string
	Capabilities            translationlanguage.Capabilities
	MaxCodePoints, MaxBytes int
	MaxUTF16Units           int
	Admitted                bool
	UnavailableReason       string
	Recipients              []string
	Route                   Route
	Experimental, Cloud     bool
	TermsURL, PrivacyURL    string
}

type Request struct {
	Provider, Text     string
	Source, Target     string
	PreferredLanguages []string
}

type Result struct {
	Provider, Text, Source, Target string
	Identity                       SessionIdentity
	SameLanguage                   bool
	UnknownSource                  bool
	UnchangedWarning               bool
	NoSuitableTarget               bool
}

type Category string

const (
	Cancelled        Category = "cancelled"
	Network          Category = "network"
	Timeout          Category = "timeout"
	RateLimited      Category = "rate_limited"
	AccessDenied     Category = "access_denied"
	Unsupported      Category = "unsupported"
	TooLong          Category = "too_long"
	Unavailable      Category = "unavailable"
	InvalidInput     Category = "invalid_input"
	InvalidResponse  Category = "invalid_response"
	Busy             Category = "busy"
	RouteUnavailable Category = "route_unavailable"
)

// Error contains only safe category and remaining admission delay, never provider errors or text.
type Error struct {
	Category   Category
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	switch e.Category {
	case Cancelled:
		return "Translation was cancelled."
	case Network:
		return "Could not connect to the translation service."
	case Timeout:
		return "Translation timed out. Try again."
	case RateLimited:
		return "Too many requests. Wait before translating again."
	case AccessDenied:
		return "The translation service blocked this request."
	case Unsupported:
		return "Choose a supported source and target language."
	case TooLong:
		return "Text exceeds the translation limit."
	case Unavailable:
		return "This translation provider is unavailable."
	case RouteUnavailable:
		return "Translation route is unavailable. Check General Settings or choose Direct."
	case InvalidInput:
		return "Enter valid text and language choices."
	case Busy:
		return "A translation is already running for this provider."
	default:
		return "The translation service returned an invalid result."
	}
}

// exchange is one bounded HTTP translation, not a complete language operation.
type (
	exchange struct{ Text, Source, Target string }
	adapter  interface {
		translate(context.Context, string, string, string) (exchange, error)
	}
)
