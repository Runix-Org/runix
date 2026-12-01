package usage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// openTestStore supplies real persistence for capabilities not intercepted by a test wrapper.
func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), Environment{StateHome: t.TempDir()})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close(context.Background())) })
	return store
}
