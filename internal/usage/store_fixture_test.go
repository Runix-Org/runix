package usage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"runix/internal/datadb"
)

func openTestPreferences(t *testing.T, env Environment) *PreferenceStore {
	t.Helper()
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.StateHome + ".data"})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, data.Close(context.Background())) })
	preferences, err := OpenPreferences(context.Background(), data, env)
	require.NoError(t, err)
	return preferences
}

func (s *StoreSuite) openPreferences(env Environment) *PreferenceStore {
	s.T().Helper()
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.StateHome + ".data"})
	require.NoError(s.T(), err)
	s.T().Cleanup(func() { require.NoError(s.T(), data.Close(context.Background())) })
	preferences, err := OpenPreferences(context.Background(), data, env)
	require.NoError(s.T(), err)
	return preferences
}

func openTestPreferenceOpener(t *testing.T, env Environment) func(context.Context) (PreferenceStorage, error) {
	t.Helper()
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.StateHome + ".data"})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, data.Close(context.Background())) })
	return func(ctx context.Context) (PreferenceStorage, error) {
		return OpenPreferences(ctx, data, env)
	}
}

// openTestStore supplies real persistence for capabilities not intercepted by a test wrapper.
func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), Environment{StateHome: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close(context.Background())) })
	return store
}
