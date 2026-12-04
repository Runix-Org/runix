package hotkeysettings

import "context"

// DialogContext carries transient native parent and activation data to portal dialogs.
// Callers must not persist or log ActivationToken.
type DialogContext struct {
	ParentWindow    string
	ActivationToken string
}

type dialogContextKey struct{}

// WithDialogContext returns a context carrying transient dialog presentation data.
func WithDialogContext(ctx context.Context, value DialogContext) context.Context {
	return context.WithValue(ctx, dialogContextKey{}, value)
}

// DialogContextFrom returns transient dialog presentation data, or its zero value.
func DialogContextFrom(ctx context.Context) DialogContext {
	value, _ := ctx.Value(dialogContextKey{}).(DialogContext)
	return value
}
