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
	Instance   uint64 `json:"instance"`
}

type applicationPreviewField struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Value     string `json:"value"`
	Section   string `json:"section"`
	CopyLabel string `json:"copy_label"`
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
	CopyAll string                     `json:"copy_all"`
}

type applicationPreviewSnapshot struct {
	Sequence uint64              `json:"sequence"`
	Preview  *applicationPreview `json:"preview"`
	Busy     bool                `json:"busy"`
}

type applicationPreviewAdapter struct {
	model      *qt.QAbstractListModel
	results    *searchview.Adapter
	catalog    func() *launchable.Catalog
	provider   *desktop.Provider
	icons      *icons.Source
	publisher  *notifications.Service
	operations applicationPreviewOperations
	sequence   uint64
	preview    *applicationPreview
	stopped    bool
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
		encoded, _ := json.Marshal(applicationPreviewSnapshot{
			Sequence: a.sequence, Preview: a.preview, Busy: a.operations.busy,
		})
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
		a.sequence++
		a.operations.target = launchable.Target{}
		a.preview = nil
		a.publish()
		return true
	case "open":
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
		a.operations.target = target
		a.operations.path = captured.Entry.Source.Path
		a.publish()
		return true
	case "launch", "reveal":
		return a.operate(command)
	case "copy":
		if a.preview == nil || command.Generation != a.sequence {
			return false
		}
		text, ok := a.copyValue(command.ID)
		if !ok {
			return false
		}
		qt.QGuiApplication_Clipboard().SetText(text)
		if a.publisher != nil {
			a.publisher.Create(notifications.Message{
				Source: "application-preview", Group: "copy", Severity: notifications.Success,
				Title: "Copied to Clipboard", Persistence: notifications.Ephemeral,
			})
		}
		return true
	default:
		return false
	}
}

func (a *applicationPreviewAdapter) copyValue(id string) (string, bool) {
	if id == "all" {
		return a.preview.CopyAll, a.preview.CopyAll != ""
	}
	for _, field := range a.preview.Fields {
		if field.ID == id && field.Value != "" {
			return field.Value, true
		}
	}
	for _, action := range a.preview.Actions {
		prefix := "action:" + action.ID + ":"
		if strings.HasPrefix(id, prefix) {
			switch strings.TrimPrefix(id, prefix) {
			case "name":
				return action.Name, action.Name != ""
			case "id":
				return action.ID, action.ID != ""
			case "exec":
				return action.Exec, action.Exec != ""
			}
		}
	}
	return "", false
}

func applicationPreviewCopyLabel(id string) string {
	switch id {
	case "name":
		return "Copy Application Name"
	case "generic-name":
		return "Copy Generic Name"
	case "comment":
		return "Copy Description"
	case "desktop-id":
		return "Copy Desktop ID"
	case "source-path":
		return "Copy Desktop File Path"
	case "resolved-path":
		return "Copy Resolved Path"
	case "exec":
		return "Copy Launch Command"
	case "working-directory":
		return "Copy Working Directory"
	case "terminal":
		return "Copy Run in Terminal"
	case "dbus":
		return "Copy D-Bus Activation"
	case "keywords":
		return "Copy Keywords"
	default:
		return ""
	}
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
		if value == "" {
			return
		}
		preview.Fields = append(preview.Fields, applicationPreviewField{
			ID: id, Label: label, Value: value, Section: section, CopyLabel: applicationPreviewCopyLabel(id),
		})
	}
	add("name", "Name", selected(entry.Name), "Description")
	add("generic-name", "Generic Name", selected(entry.GenericName), "Description")
	add("comment", "Description", selected(entry.Comment), "Description")
	keywords := entry.Keywords.Selected
	if len(keywords) == 0 {
		keywords = entry.Keywords.Base
	}
	add("desktop-id", "Desktop ID", entry.Source.ID, "Desktop Entry")
	add("source-path", "Desktop File", entry.Source.Path, "Desktop Entry")
	if record.ResolvedPath != "" && record.ResolvedPath != entry.Source.Path {
		add("resolved-path", "Resolved Path", record.ResolvedPath, "Desktop Entry")
	}
	add("exec", "Launch Command", entry.Exec.Raw, "Desktop Entry")
	add("working-directory", "Working Directory", entry.Path, "Desktop Entry")
	if entry.Terminal {
		add("terminal", "Run in Terminal", "Yes", "Desktop Entry")
	}
	if entry.DBusActivatable {
		add("dbus", "D-Bus Activation", "Yes (used instead of Exec)", "Desktop Entry")
	}
	add("keywords", "Keywords", strings.Join(keywords, ", "), "Keywords")
	for _, action := range entry.Actions {
		name := selected(action.Name)
		actionIcon := ""
		if value := selected(action.Icon); value != "" {
			actionIcon = iconURL(value)
		}
		preview.Actions = append(preview.Actions, applicationPreviewAction{
			ID: action.ID, Name: name, Icon: actionIcon, Exec: action.Exec.Raw,
		})
	}
	preview.CopyAll = copyAllText(preview)
	return preview
}

func copyAllText(preview *applicationPreview) string {
	groups := make([]string, 0, len(preview.Actions)+3)
	var description, desktopEntry, keywordRecords []string
	for _, field := range preview.Fields {
		record := field.Label + ": " + field.Value
		switch field.Section {
		case "Description":
			description = append(description, record)
		case "Desktop Entry":
			desktopEntry = append(desktopEntry, record)
		case "Keywords":
			keywordRecords = append(keywordRecords, record)
		}
	}
	if len(description) > 0 {
		groups = append(groups, strings.Join(description, "\n"))
	}
	if len(desktopEntry) > 0 {
		groups = append(groups, strings.Join(desktopEntry, "\n"))
	}
	for _, action := range preview.Actions {
		var records []string
		if action.Name != "" {
			records = append(records, "Name: "+action.Name)
		}
		if action.ID != "" {
			records = append(records, "ID: "+action.ID)
		}
		if action.Exec != "" {
			records = append(records, "Exec: "+action.Exec)
		}
		if len(records) > 0 {
			groups = append(groups, "Desktop Action ("+action.ID+" / "+action.Name+"):\n"+strings.Join(records, "\n"))
		}
	}
	if len(keywordRecords) > 0 {
		groups = append(groups, strings.Join(keywordRecords, "\n"))
	}
	return strings.Join(groups, "\n\n")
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
	if a.model == nil {
		return
	}
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *applicationPreviewAdapter) stop() {
	a.stopped = true
	a.operations.stop()
	a.sequence++
	a.preview = nil
	if a.model != nil {
		a.publish()
	}
}
