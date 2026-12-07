package product

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/desktop"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/ui/icons"
	"runix/internal/ui/searchview"
)

type applicationPreviewCommand struct {
	Action     string `json:"action"`
	ID         string `json:"id"`
	Generation uint64 `json:"generation"`
}

type applicationPreviewField struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Value   string `json:"value"`
	Section string `json:"section"`
}

type applicationPreviewAction struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
	Exec string `json:"exec"`
}

type applicationPreview struct {
	Title   string                     `json:"title"`
	Icon    string                     `json:"icon"`
	Fields  []applicationPreviewField  `json:"fields"`
	Actions []applicationPreviewAction `json:"actions"`
}

type applicationPreviewSnapshot struct {
	Sequence uint64              `json:"sequence"`
	Preview  *applicationPreview `json:"preview"`
}

type applicationPreviewAdapter struct {
	model     *qt.QAbstractListModel
	results   *searchview.Adapter
	catalog   func() *launchable.Catalog
	provider  *desktop.Provider
	icons     *icons.Source
	publisher *notifications.Service
	sequence  uint64
	preview   *applicationPreview
	stopped   bool
}

func installApplicationPreview(engine *qml.QQmlApplicationEngine, results *searchview.Adapter,
	catalog func() *launchable.Catalog, provider *desktop.Provider, iconSource *icons.Source,
	publisher *notifications.Service,
) *applicationPreviewAdapter {
	a := &applicationPreviewAdapter{
		model: qt.NewQAbstractListModel2(engine.QObject), results: results, catalog: catalog,
		provider: provider, icons: iconSource, publisher: publisher,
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
		encoded, _ := json.Marshal(applicationPreviewSnapshot{Sequence: a.sequence, Preview: a.preview})
		return qt.NewQVariant14(string(encoded))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command applicationPreviewCommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		return a.command(command)
	})
	engine.RootContext().SetContextProperty("applicationPreviewState", a.model.QObject)
	return a
}

func (a *applicationPreviewAdapter) command(command applicationPreviewCommand) bool {
	if a.stopped {
		return false
	}
	switch command.Action {
	case "clear":
		a.preview = nil
		a.publish()
		return true
	case "open":
	default:
		return false
	}
	displayed, ok := a.results.CaptureTarget(command.ID, command.Generation)
	if !ok {
		return false
	}
	record, target, ok := a.catalog().Lookup(command.ID)
	if !ok || record.CatalogGeneration != displayed.CatalogGeneration ||
		record.ProviderID != displayed.ProviderID || target.Identity.ProviderID != "desktop" {
		return false
	}
	captured, err := a.provider.Preview(target.Identity.ItemID, target.Generation)
	if err != nil {
		a.report(err)
		return false
	}
	a.sequence++
	a.preview = a.project(captured)
	a.publish()
	return true
}

func (a *applicationPreviewAdapter) project(record desktop.Record) *applicationPreview {
	entry := record.Entry
	selected := func(value desktop.Text) string {
		if value.Selected != "" {
			return value.Selected
		}
		return value.Base
	}
	iconURL := func(value string) string {
		if filepath.IsAbs(value) {
			return a.icons.URL("", value)
		}
		return a.icons.URL(value, "")
	}
	preview := &applicationPreview{
		Title:   selected(entry.Name),
		Icon:    iconURL(selected(entry.Icon)),
		Fields:  make([]applicationPreviewField, 0, 11),
		Actions: make([]applicationPreviewAction, 0, len(entry.Actions)),
	}
	add := func(id, label, value, section string) {
		if value != "" {
			preview.Fields = append(preview.Fields, applicationPreviewField{
				ID: id, Label: label, Value: value, Section: section,
			})
		}
	}
	add("name", "Name", selected(entry.Name), "Description")
	add("generic-name", "Generic name", selected(entry.GenericName), "Description")
	add("comment", "Comment", selected(entry.Comment), "Description")
	keywords := entry.Keywords.Selected
	if len(keywords) == 0 {
		keywords = entry.Keywords.Base
	}
	add("keywords", "Keywords", strings.Join(keywords, ", "), "Description")
	add("desktop-id", "Desktop ID", entry.Source.ID, "Source")
	add("source-path", "Desktop file", entry.Source.Path, "Source")
	if record.ResolvedPath != "" && record.ResolvedPath != entry.Source.Path {
		add("resolved-path", "Resolved path", record.ResolvedPath, "Source")
	}
	add("exec", "Exec", entry.Exec.Raw, "Launch")
	add("working-directory", "Working directory", entry.Path, "Launch")
	if entry.Terminal {
		add("terminal", "Run in terminal", "Yes", "Launch")
	}
	if entry.DBusActivatable {
		add("dbus", "D-Bus activation", "Yes (used instead of Exec)", "Launch")
	}
	for _, action := range entry.Actions {
		name := selected(action.Name)
		if name == "" {
			continue
		}
		actionIcon := ""
		if value := selected(action.Icon); value != "" {
			actionIcon = iconURL(value)
		}
		preview.Actions = append(preview.Actions, applicationPreviewAction{
			ID: action.ID, Name: name, Icon: actionIcon, Exec: action.Exec.Raw,
		})
	}
	return preview
}

func (a *applicationPreviewAdapter) report(err error) {
	if a.publisher != nil {
		a.publisher.Create(notifications.Message{
			Source: "application-preview", Group: "open", Severity: notifications.Warning,
			Title: "Could not open application preview", SessionDetails: err.Error(),
		})
	}
}

func (a *applicationPreviewAdapter) publish() {
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *applicationPreviewAdapter) stop() {
	a.stopped = true
	a.preview = nil
	if a.model != nil {
		a.publish()
	}
}
