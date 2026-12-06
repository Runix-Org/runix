package networksettings

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"runix/internal/datadb"
	"runix/internal/preferences"
)

func testPreferences(t testing.TB) *preferences.Database {
	t.Helper()
	owner, err := datadb.Open(context.Background(), datadb.Environment{
		DataHome: filepath.Join(t.TempDir(), "DATA"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	return preferences.NewDatabase(owner)
}

type failingValues struct{ preferences.Values }

func (f failingValues) Update(func(map[string]json.RawMessage) error) error {
	return errors.New("fixture settings write failure")
}

type failNextValues struct {
	preferences.Values
	failNext bool
}

func (f *failNextValues) Update(change func(map[string]json.RawMessage) error) error {
	if f.failNext {
		f.failNext = false
		return errors.New("fixture settings write failure")
	}
	return f.Values.Update(change)
}
