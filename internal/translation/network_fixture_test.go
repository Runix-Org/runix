package translation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"runix/internal/datadb"
	"runix/internal/preferences"
)

func networkPreferences(t *testing.T) *preferences.Database {
	t.Helper()
	data, err := datadb.Open(t.Context(), datadb.Environment{DataHome: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, data.Close(context.Background())) })
	return preferences.NewDatabase(data)
}
