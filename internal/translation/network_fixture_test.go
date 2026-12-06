package translation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"runix/internal/datadb"
	"runix/internal/networksettings"
	"runix/internal/preferences"
	"runix/internal/secretstorage"
)

func networkPreferences(t *testing.T) *preferences.Database {
	t.Helper()
	data, err := datadb.Open(t.Context(), datadb.Environment{DataHome: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, data.Close(context.Background())) })
	return preferences.NewDatabase(data)
}

func testNetworkManager(t *testing.T, values preferences.Values) *networksettings.Manager {
	t.Helper()
	secrets, err := secretstorage.New(values)
	require.NoError(t, err)
	t.Cleanup(secrets.Close)
	manager, err := networksettings.New(values, secrets)
	require.NoError(t, err)
	t.Cleanup(manager.Close)
	return manager
}
