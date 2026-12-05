package product

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"runix/internal/datadb"
	"runix/internal/preferences"
)

func seedCurrentSettings(t *testing.T, dataHome string, settings map[string]json.RawMessage) {
	t.Helper()
	data, err := datadb.Open(t.Context(), datadb.Environment{DataHome: dataHome})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, data.Close(context.Background())) })
	values := preferences.NewDatabase(data)
	require.NoError(t, values.Update(func(current map[string]json.RawMessage) error {
		for key, value := range settings {
			current[key] = value
		}
		return nil
	}))
}

func seedShortcutOnboardingDismissed(t *testing.T, dataHome string) {
	t.Helper()
	seedCurrentSettings(t, dataHome, map[string]json.RawMessage{
		"shortcut_onboarding_dismissed": json.RawMessage("true"),
	})
}
