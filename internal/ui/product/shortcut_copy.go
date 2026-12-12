package product

import (
	"encoding/json"

	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/search"
	"runix/internal/shortcuts"
	"runix/internal/ui/searchview"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
)

type shortcutCopyCommand struct {
	ID         string `json:"id"`
	Generation uint64 `json:"generation"`
}

type shortcutCopyAdapter struct {
	model     *qt.QAbstractListModel
	provider  *shortcuts.Provider
	results   *searchview.Adapter
	catalog   func() *launchable.Catalog
	publisher notifications.Publisher
	stopped   bool
}

func installShortcutCopy(engine *qml.QQmlApplicationEngine, provider *shortcuts.Provider,
	results *searchview.Adapter, catalog func() *launchable.Catalog, publisher notifications.Publisher,
) *shortcutCopyAdapter {
	a := &shortcutCopyAdapter{
		model: qt.NewQAbstractListModel2(engine.QObject), provider: provider,
		results: results, catalog: catalog, publisher: publisher,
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
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14("{}")
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command shortcutCopyCommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		return a.copy(command)
	})
	engine.RootContext().SetContextProperty("shortcutCopyState", a.model.QObject)
	return a
}

func (a *shortcutCopyAdapter) copy(command shortcutCopyCommand) bool {
	if a.stopped || command.ID == "" || command.Generation == 0 {
		return false
	}
	displayed, ok := a.results.CaptureTarget(command.ID, command.Generation)
	if !ok {
		return false
	}
	target, ok := capturedShortcutTarget(command.ID, displayed, a.catalog())
	if !ok {
		return false
	}
	item, err := a.provider.Capture(target.Identity.ItemID, target.Generation)
	if err != nil {
		return false
	}
	qt.QGuiApplication_Clipboard().SetText(item.URL)
	if a.publisher != nil {
		a.publisher.Create(notifications.Message{
			Source: "shortcut", Group: "copy-url", Severity: notifications.Success,
			Title: "Copied to Clipboard", Persistence: notifications.Ephemeral,
		})
	}
	return true
}

func capturedShortcutTarget(id string, displayed search.Record, catalog *launchable.Catalog) (launchable.Target, bool) {
	if catalog == nil || id == "" {
		return launchable.Target{}, false
	}
	record, target, ok := catalog.Lookup(id)
	if !ok || displayed.ID != id || displayed.ProviderID != "shortcut" ||
		record.CatalogGeneration != displayed.CatalogGeneration ||
		target.Identity.ProviderID != "shortcut" || target.Identity.ItemID == "" {
		return launchable.Target{}, false
	}
	return target, true
}

func (a *shortcutCopyAdapter) stop() {
	a.stopped = true
}
