// Package appearanceview delivers the shared active appearance to QML.
package appearanceview

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"

	"runix/internal/appearance"
	"runix/internal/notifications"
	"runix/internal/theme"
	"runix/internal/themeimports"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
)

//go:embed Appearance.qml
var document []byte

const (
	snapshotRole = int(qt.UserRole) + 1
	commandRole  = int(qt.UserRole) + 2
)

type themeOption struct {
	ID                  string           `json:"id"`
	Name                string           `json:"name"`
	Author              string           `json:"author"`
	AuthorUsername      string           `json:"author_username"`
	Appearance          theme.Appearance `json:"appearance"`
	Background          string           `json:"background"`
	BackgroundSecondary string           `json:"background_secondary"`
	Text                string           `json:"text"`
	Selection           string           `json:"selection"`
}

// Adapter owns the appearance model; Delete must follow destruction of its QML engine.
type Adapter struct {
	model            *qt.QAbstractListModel
	root             *qt.QModelIndex
	state            *appearance.State
	lightThemes      []themeOption
	darkThemes       []themeOption
	stopped          bool
	encoded          string
	importStatus     string
	importValidation bool
	notifications    notifications.Publisher
	lastEvent        string
	mutationBusy     bool
	operationID      uint64
	completedID      uint64
	operationSuccess bool
	operationError   string
	worker           sync.WaitGroup
	confirmed        appearance.Snapshot
	pendingScheme    appearance.Scheme
	hasPendingScheme bool
}
type colorValue struct {
	R float64 `json:"r"`
	G float64 `json:"g"`
	B float64 `json:"b"`
	A float64 `json:"a"`
}

type sampleValue struct {
	Context theme.Context `json:"context"`
	Y       float64       `json:"y"`
	Color   colorValue    `json:"color"`
}

type diagnosticValue struct {
	Minimum float64     `json:"minimum"`
	Target  float64     `json:"target"`
	Passing bool        `json:"passing"`
	Changed bool        `json:"changed"`
	Worst   sampleValue `json:"worst"`
}

type foregroundValue struct {
	Name       string          `json:"name"`
	Original   colorValue      `json:"original"`
	Effective  colorValue      `json:"effective"`
	Contexts   []theme.Context `json:"contexts"`
	Diagnostic diagnosticValue `json:"diagnostic"`
}

type rolesValue struct {
	Original        theme.Colors          `json:"original"`
	ImproveContrast bool                  `json:"improve_contrast"`
	Surfaces        map[string]colorValue `json:"surfaces"`
	Foregrounds     []foregroundValue     `json:"foregrounds"`
}

type payload struct {
	Preferences      appearance.Preferences `json:"preferences"`
	Scheme           appearance.Scheme      `json:"scheme"`
	ActiveID         string                 `json:"active_id"`
	Name             string                 `json:"name"`
	Appearance       theme.Appearance       `json:"appearance"`
	FallbackReason   string                 `json:"fallback_reason"`
	Error            string                 `json:"error"`
	Roles            rolesValue             `json:"roles"`
	LightThemes      []themeOption          `json:"light_themes"`
	DarkThemes       []themeOption          `json:"dark_themes"`
	ImportStatus     string                 `json:"import_status"`
	ImportValidation bool                   `json:"import_validation"`
	MutationBusy     bool                   `json:"mutation_busy"`
	OperationID      uint64                 `json:"operation_id"`
	CompletedID      uint64                 `json:"completed_operation_id"`
	OperationSuccess bool                   `json:"operation_success"`
	OperationError   string                 `json:"operation_error"`
}

// Install exposes activeAppearance and appearanceStateModel. Qt.styleHints.colorScheme
// and its colorSchemeChanged notification drive the system scheme directly in QML.
func Install(engine *qml.QQmlApplicationEngine) (*Adapter, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("locate user config directory: %w", err)
	}
	catalog, err := theme.Bundled()
	if err != nil {
		return nil, fmt.Errorf("load theme catalog: %w", err)
	}
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/appearanceview/Appearance.qml")
	defer url.Delete()
	component.SetData(document, url)
	if !component.IsReady() {
		return nil, fmt.Errorf("load appearance component: %s", component.ErrorString())
	}
	a := &Adapter{
		model: qt.NewQAbstractListModel(), root: qt.NewQModelIndex(), state: appearance.New(root, catalog),
	}
	a.confirmed = a.state.Snapshot()
	a.refreshThemes()
	a.encode()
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
		return qt.NewQVariant14(a.encoded)
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Op          string                 `json:"op"`
			Preferences appearance.Preferences `json:"preferences"`
			JSON        string                 `json:"json"`
			Path        string                 `json:"path"`
			Scheme      appearance.Scheme      `json:"scheme"`
		}
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		accepted := true
		a.importValidation = false
		switch command.Op {
		case "validate_json":
			_, importErr := themeimports.ParseOriginal([]byte(command.JSON))
			a.importStatus = ""
			if importErr != nil {
				a.importStatus = importErr.Error()
				accepted = false
			}
			a.importValidation = importErr != nil
		case "validate_path":
			a.importStatus = ""
			if err := themeimports.ValidatePath(command.Path); err != nil {
				a.importStatus = err.Error()
				a.importValidation = true
				accepted = false
			}
		case "scheme":
			if a.mutationBusy {
				a.pendingScheme = command.Scheme
				a.hasPendingScheme = true
			} else {
				a.state.SetScheme(command.Scheme)
				a.confirmed = a.state.Snapshot()
			}
		case "preferences", "import_json", "import_file":
			if a.mutationBusy {
				return false
			}
			a.mutationBusy = true
			a.operationID++
			a.operationError = ""
			a.publish()
			a.startMutation(a.operationID, command.Op, command.Preferences, command.JSON, command.Path)
			return true
		default:
			return false
		}
		a.publish()
		return accepted
	})

	engine.RootContext().SetContextProperty("appearanceStateModel", a.model.QObject)
	object := component.Create(engine.RootContext())
	if object == nil {
		a.Delete()
		return nil, fmt.Errorf("create active appearance object: see Qt errors above")
	}
	object.SetParent(engine.QObject)
	engine.RootContext().SetContextProperty("activeAppearance", object)
	return a, nil
}

func (a *Adapter) startMutation(id uint64, op string, prefs appearance.Preferences, source, path string) {
	a.worker.Add(1)
	go func() {
		defer a.worker.Done()
		var err error
		var entry theme.Entry
		switch op {
		case "preferences":
			err = a.state.SetPreferences(prefs)
		case "import_json":
			entry, err = a.state.Import([]byte(source))
		case "import_file":
			if err = themeimports.ValidatePath(path); err == nil {
				entry, err = a.state.ImportFile(path)
			}
		}
		mainthread.Start(func() {
			if a.stopped || id != a.operationID {
				return
			}
			a.mutationBusy = false
			a.completedID = id
			a.operationSuccess = err == nil
			a.operationError = ""
			if op == "import_json" || op == "import_file" {
				a.importValidation = errors.Is(err, themeimports.ErrValidation)
				if err == nil {
					a.refreshThemes()
					a.importStatus = fmt.Sprintf(
						"Imported %s. Select it in the %s theme list.", entry.Name, entry.Appearance,
					)
				} else {
					a.operationError = err.Error()
					if a.importValidation {
						a.importStatus = err.Error()
					} else {
						a.importStatus = "The theme was not saved. Open notification details, then try again."
						a.publishImportFailure(err)
					}
				}
			} else if err != nil {
				a.operationError = err.Error()
			}
			if a.hasPendingScheme {
				a.state.SetScheme(a.pendingScheme)
				a.hasPendingScheme = false
			}
			a.confirmed = a.state.Snapshot()
			a.publish()
		})
	}()
}

// SetNotifications supplies the application event publisher and reports the
// current appearance fallback/error once, followed by later state transitions.
func (a *Adapter) SetNotifications(p notifications.Publisher) {
	a.notifications = p
	a.publishAppearanceState()
}

func (a *Adapter) publishAppearanceState() {
	snapshot := a.confirmed
	identity := snapshot.Error + "\x00" + snapshot.FallbackReason
	if identity == a.lastEvent {
		return
	}
	a.lastEvent = identity
	if a.notifications == nil {
		return
	}
	if snapshot.Error != "" {
		a.notifications.Create(notifications.Message{
			Source: "appearance", Group: "apply", Severity: notifications.Error,
			Title: "Could not apply the selected appearance", SessionDetails: snapshot.Error,
			Actions: []notifications.Action{{
				ID: "appearance-settings", Label: "Open Appearance Settings",
				Kind: "settings", Section: "appearance", Enabled: true,
			}},
		})
	}
	if snapshot.FallbackReason != "" {
		a.notifications.Create(notifications.Message{
			Source: "appearance", Group: "fallback", Severity: notifications.Warning,
			Title: "Using an appearance fallback", SessionDetails: snapshot.FallbackReason,
			Actions: []notifications.Action{{
				ID: "appearance-settings", Label: "Open Appearance Settings",
				Kind: "settings", Section: "appearance", Enabled: true,
			}},
		})
	}
}

func (a *Adapter) publishImportFailure(err error) {
	if err == nil || a.notifications == nil {
		return
	}
	a.notifications.Create(notifications.Message{
		Source: "appearance", Group: "import", Severity: notifications.Error,
		Title: "Could not import the appearance", SessionDetails: err.Error(),
		Actions: []notifications.Action{{
			ID: "appearance-settings", Label: "Open Appearance Settings",
			Kind: "settings", Section: "appearance", Enabled: true,
		}},
	})
}

func (a *Adapter) snapshot() payload {
	s := a.confirmed
	roles := rolesValue{
		Original: s.Roles.Original, ImproveContrast: s.Roles.ImproveContrast,
		Surfaces:    make(map[string]colorValue, 30),
		Foregrounds: make([]foregroundValue, 0, len(s.Roles.Foregrounds)),
	}
	surfaces := s.Roles.Surfaces
	for name, color := range map[string]theme.Color{
		"b0": surfaces.B0, "b1": surfaces.B1, "selected": surfaces.Selected,
		"hover": surfaces.Hover, "press": surfaces.Press,
		"field": surfaces.Field, "button": surfaces.Button, "separator": surfaces.Separator, "border": surfaces.Border,
		"hover_border": surfaces.HoverBorder, "disabled_border": surfaces.DisabledBorder,
		"disabled_track": surfaces.DisabledTrack,
		"track":          surfaces.Track, "scrollbar": surfaces.Scrollbar, "scrollbar_hover": surfaces.ScrollbarHover,
		"scrollbar_pressed": surfaces.ScrollbarPressed, "scrim": surfaces.Scrim,
		"selection": surfaces.Selection, "checked": surfaces.Checked,
	} {
		roles.Surfaces[name] = colorJSON(color)
	}
	for i, color := range surfaces.Tags {
		roles.Surfaces[fmt.Sprintf("tag_%d", i)] = colorJSON(color)
	}
	for _, foreground := range s.Roles.Foregrounds {
		d := foreground.Diagnostic
		roles.Foregrounds = append(roles.Foregrounds, foregroundValue{
			Name: foreground.Name, Original: colorJSON(foreground.Original),
			Effective: colorJSON(foreground.Effective), Contexts: foreground.Contexts,
			Diagnostic: diagnosticValue{
				Minimum: d.Minimum, Target: d.Target, Passing: d.Passing, Changed: d.Changed,
				Worst: sampleValue{Context: d.Worst.Context, Y: d.Worst.Y, Color: colorJSON(d.Worst.Color)},
			},
		})
	}
	return payload{
		Preferences: s.Preferences, Scheme: s.Scheme, ActiveID: s.ActiveID, Name: s.Name,
		Appearance: s.Appearance, FallbackReason: s.FallbackReason, Error: s.Error, Roles: roles,
		LightThemes: a.lightThemes, DarkThemes: a.darkThemes,
		ImportStatus: a.importStatus, ImportValidation: a.importValidation,
		MutationBusy: a.mutationBusy, OperationID: a.operationID, CompletedID: a.completedID,
		OperationSuccess: a.operationSuccess, OperationError: a.operationError,
	}
}

func colorJSON(c theme.Color) colorValue { return colorValue{R: c.R, G: c.G, B: c.B, A: c.A} }

func themeOptions(entries []theme.Entry) []themeOption {
	options := make([]themeOption, 0, len(entries))
	for _, entry := range entries {
		options = append(options, themeOption{
			ID: entry.ID, Name: entry.Name, Author: entry.Author, AuthorUsername: entry.AuthorUsername,
			Appearance: entry.Appearance,
			Background: rgbHex(entry.Colors.Background), BackgroundSecondary: rgbHex(entry.Colors.BackgroundSecondary),
			Text: rgbHex(entry.Colors.Text), Selection: rgbHex(entry.Colors.Selection),
		})
	}
	return options
}

func rgbHex(c theme.RGB) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

func (a *Adapter) refreshThemes() {
	a.lightThemes = themeOptions(a.state.Themes(theme.Light))
	a.darkThemes = themeOptions(a.state.Themes(theme.Dark))
}

func (a *Adapter) encode() {
	data, _ := json.Marshal(a.snapshot())
	a.encoded = string(data)
}

func (a *Adapter) publish() {
	a.encode()
	a.publishAppearanceState()
	index := a.model.Index(0, 0, a.root)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

// Stop joins storage work and makes queued GUI deliveries inert.
func (a *Adapter) Stop() {
	if a.stopped {
		return
	}
	a.stopped = true
	a.worker.Wait()
}

// Delete releases Qt model resources after the engine and its consumers are gone.
func (a *Adapter) Delete() {
	a.Stop()
	runtime.SetFinalizer(a.model, nil)
	runtime.SetFinalizer(a.root, nil)
	a.model.Delete()
	a.root.Delete()
}
