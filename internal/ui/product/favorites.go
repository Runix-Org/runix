package product

import (
	"encoding/json"
	"runtime"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/launchable"
	"runix/internal/ui/searchview"
	"runix/internal/usage"
)

type favoriteCommand struct {
	ID         string `json:"id"`
	Generation uint64 `json:"generation"`
	Operation  uint64 `json:"operation"`
	Pinned     bool   `json:"pinned"`
}

type favoriteAdapter struct {
	model         *qt.QAbstractListModel
	history       *usage.Session
	results       *searchview.Adapter
	catalog       func() *launchable.Catalog
	previous      *usage.PreferenceSnapshot
	editingPaused func() bool
}

func installFavorites(engine *qml.QQmlApplicationEngine, history *usage.Session,
	results *searchview.Adapter, catalog func() *launchable.Catalog,
) *favoriteAdapter {
	a := &favoriteAdapter{
		model:   qt.NewQAbstractListModel2(engine.QObject),
		history: history, results: results, catalog: catalog, previous: history.Favorites(),
	}
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		preferences := history.Favorites()
		value := struct {
			Known     bool   `json:"known"`
			Pending   bool   `json:"pending"`
			Operation uint64 `json:"operation"`
		}{preferences.Known(), preferences.Operation().Pending, preferences.Operation().ID}
		encoded, _ := json.Marshal(value)
		return qt.NewQVariant14(string(encoded))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command favoriteCommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		return a.set(command)
	})
	engine.RootContext().SetContextProperty("favoriteState", a.model.QObject)
	return a
}

func (a *favoriteAdapter) set(command favoriteCommand) bool {
	if a.editingPaused != nil && a.editingPaused() {
		return false
	}
	preferences := a.history.Favorites()
	if !preferences.Known() || preferences.Operation().Pending || preferences.Operation().ID != command.Operation {
		return false
	}
	displayed, ok := a.results.CaptureTarget(command.ID, command.Generation)
	if !ok {
		return false
	}
	record, target, ok := a.catalog().Lookup(command.ID)
	if !ok || record.CatalogGeneration != displayed.CatalogGeneration {
		return false
	}
	switch target.Identity.ProviderID {
	case "desktop", "shortcut", "runix", "note":
	default:
		return false
	}
	if preferences.Contains(target.Identity) == command.Pinned {
		return false
	}
	_, err := a.history.SetFavorite(target.Identity, command.Pinned)
	if err != nil {
		return false
	}
	// Publish admission immediately so a second GUI command cannot reuse this descriptor.
	a.refresh()
	return true
}

// refresh publishes operation state without replacing usable search rows during a write.
// A successful commit alone asks the result owner to reveal an explicitly moved selection.
func (a *favoriteAdapter) refresh() bool {
	current := a.history.Favorites()
	previous := a.previous
	a.previous = current
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
	op := current.Operation()
	committed := current.Known() && !op.Pending && op.Err == nil &&
		(!previous.Known() || op.ID != 0 && (previous.Operation().Pending || previous.Operation().ID != op.ID))
	if committed {
		a.results.RefreshPreferences(op.Identity.String())
	}
	return committed
}
