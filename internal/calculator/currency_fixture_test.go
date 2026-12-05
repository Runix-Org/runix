package calculator

import (
	"context"
	"path/filepath"
	"testing"

	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/usage"
)

func currencyPolicyFixture(t *testing.T, root string) *preferences.Database {
	t.Helper()
	owner, err := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(root, "DATA")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	return preferences.NewDatabase(owner)
}

func currencyMetadataFixture(t *testing.T, root string) *preferences.Database {
	t.Helper()
	owner, err := usage.Open(context.Background(), usage.Environment{StateHome: filepath.Join(root, "STATE")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	return preferences.NewDatabase(owner)
}
