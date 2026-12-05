package product

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"runix/internal/datadb"
	"runix/internal/usage"
)

func testPreferenceStore(t *testing.T, dataHome string, env usage.Environment) *usage.PreferenceStore {
	t.Helper()
	data, err := datadb.Open(t.Context(), datadb.Environment{DataHome: dataHome})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, data.Close(context.Background())) })
	store, err := usage.OpenPreferences(t.Context(), data, env)
	require.NoError(t, err)
	return store
}

func testPreferenceSession(t *testing.T, env usage.Environment) *usage.Session {
	t.Helper()
	store := testPreferenceStore(t, filepath.Join(env.StateHome, "data"), env)
	session := usage.NewSession(env, func(context.Context) (usage.PreferenceStorage, error) {
		return store, nil
	}, nil)
	t.Cleanup(session.Close)
	return session
}
