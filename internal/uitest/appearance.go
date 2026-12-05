package uitest

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"runix/internal/appearance"
	"runix/internal/datadb"
	"runix/internal/theme"
	"runix/internal/ui/appearanceview"

	"github.com/mappu/miqt/qt6/qml"
)

// AppearanceFixture creates private XDG homes and a DATA owner for UI tests.
// The caller must close Data after the UI adapters and QML engine are torn down.
func AppearanceFixture(t *testing.T) (appearance.Environment, *theme.Catalog, *datadb.Store) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	env := appearance.Environment{
		ConfigHome: filepath.Join(root, "config"),
		DataHome:   filepath.Join(root, "data"),
		StateHome:  filepath.Join(root, "state"),
		Home:       filepath.Join(root, "home"),
	}
	for _, directory := range []string{env.ConfigHome, env.DataHome, env.StateHome, env.Home} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := theme.Bundled()
	if err != nil {
		t.Fatal(err)
	}
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: env.DataHome, Home: env.Home})
	if err != nil {
		t.Fatal(err)
	}
	return env, catalog, data
}

// InstallAppearance installs the typed appearance adapter with isolated test storage.
func InstallAppearance(t *testing.T, engine *qml.QQmlApplicationEngine) (*appearanceview.Adapter, error) {
	t.Helper()
	env, catalog, data := AppearanceFixture(t)
	t.Cleanup(func() {
		if err := data.Close(context.Background()); err != nil {
			t.Errorf("close UI test DATA: %v", err)
		}
	})
	return appearanceview.Install(engine, env, catalog, data)
}
