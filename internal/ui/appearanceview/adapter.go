// Package appearanceview delivers the shared active appearance to QML.
package appearanceview

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/appearance"
	"runix/internal/datadb"
	"runix/internal/notifications"
	"runix/internal/theme"
	"runix/internal/ui/qmlasset"
)

//go:embed Appearance.qml.gz
var documentGzip string

var document = qmlasset.MustDecode("Appearance.qml", documentGzip)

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

type problemValue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Adapter owns the appearance model; Delete must follow destruction of its QML engine.
type Adapter struct {
	model                 *qt.QAbstractListModel
	root                  *qt.QModelIndex
	state                 *appearance.State
	lightThemes           []themeOption
	darkThemes            []themeOption
	lightSelected         *themeOption
	darkSelected          *themeOption
	problems              []problemValue
	directory             string
	exportDialog          *qt.QFileDialog
	exportDialogVisible   bool
	exportAppearance      theme.Appearance
	exportID              string
	exportDirectory       string
	exportFile            string
	stopped               bool
	encoded               string
	notifications         notifications.Publisher
	lastEvent             string
	mutationBusy          bool
	operationID           uint64
	completedID           uint64
	operationSuccess      bool
	operationError        string
	worker                sync.WaitGroup
	watchStop             chan struct{}
	helpOpener            func() bool
	confirmed             appearance.Snapshot
	pendingScheme         appearance.Scheme
	hasPendingScheme      bool
	qtScheme              appearance.Scheme
	portalScheme          appearance.Scheme
	portalReady           bool
	schemeCancel          context.CancelFunc
	previewPreferences    *appearance.Preferences
	previewSnapshot       appearance.Snapshot
	pendingCatalogRefresh bool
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

type paletteValue struct {
	Preferences    appearance.Preferences `json:"preferences"`
	ActiveID       string                 `json:"active_id"`
	Name           string                 `json:"name"`
	Appearance     theme.Appearance       `json:"appearance"`
	FallbackReason string                 `json:"fallback_reason"`
	Error          string                 `json:"error"`
	Roles          rolesValue             `json:"roles"`
	LightSelected  *themeOption           `json:"light_selected"`
	DarkSelected   *themeOption           `json:"dark_selected"`
	LightStatus    string                 `json:"light_status"`
	DarkStatus     string                 `json:"dark_status"`
}
type payload struct {
	Preview             *paletteValue          `json:"preview"`
	Preferences         appearance.Preferences `json:"preferences"`
	Scheme              appearance.Scheme      `json:"scheme"`
	ActiveID            string                 `json:"active_id"`
	Name                string                 `json:"name"`
	Appearance          theme.Appearance       `json:"appearance"`
	FallbackReason      string                 `json:"fallback_reason"`
	Error               string                 `json:"error"`
	Roles               rolesValue             `json:"roles"`
	LightThemes         []themeOption          `json:"light_themes"`
	DarkThemes          []themeOption          `json:"dark_themes"`
	LightSelected       *themeOption           `json:"light_selected"`
	DarkSelected        *themeOption           `json:"dark_selected"`
	LightStatus         string                 `json:"light_status"`
	DarkStatus          string                 `json:"dark_status"`
	Problems            []problemValue         `json:"problems"`
	Directory           string                 `json:"directory"`
	ExportDialogVisible bool                   `json:"export_dialog_visible"`
	ExportAppearance    theme.Appearance       `json:"export_appearance"`
	ExportID            string                 `json:"export_id"`
	ExportDirectory     string                 `json:"export_directory"`
	ExportFile          string                 `json:"export_file"`
	MutationBusy        bool                   `json:"mutation_busy"`
	OperationID         uint64                 `json:"operation_id"`
	CompletedID         uint64                 `json:"completed_operation_id"`
	OperationSuccess    bool                   `json:"operation_success"`
	OperationError      string                 `json:"operation_error"`
}

// Install exposes activeAppearance and appearanceStateModel. Qt supplies the primary
// system scheme; the XDG Settings portal supplies it when Qt reports Unknown.
func validPreferences(p appearance.Preferences) bool {
	validMode := p.Mode == appearance.System || p.Mode == appearance.Light || p.Mode == appearance.Dark
	validBackground := p.BackgroundMode == appearance.SimulatedBackground ||
		p.BackgroundMode == appearance.DesktopBackground
	return validMode && validBackground && p.BackgroundOpacity >= 0 && p.BackgroundOpacity <= 100
}

func Install(
	engine *qml.QQmlApplicationEngine, env appearance.Environment, catalog *theme.Catalog, data *datadb.Store,
) (*Adapter, error) {
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	componentURL := qt.NewQUrl3("qrc:/runix/appearanceview/Appearance.qml")
	defer componentURL.Delete()
	component.SetData(document, componentURL)
	if !component.IsReady() {
		return nil, fmt.Errorf("load appearance component: %s", component.ErrorString())
	}
	state, err := appearance.NewWithData(env, catalog, data)
	if err != nil {
		return nil, fmt.Errorf("load appearance state: %w", err)
	}
	a := &Adapter{
		model: qt.NewQAbstractListModel(), root: qt.NewQModelIndex(), state: state,
		directory: state.Directory(), watchStop: make(chan struct{}),
	}
	a.confirmed = a.state.Snapshot()
	a.refreshThemes()
	a.refreshProblems()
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
			Scheme      appearance.Scheme      `json:"scheme"`
			Appearance  theme.Appearance       `json:"appearance"`
			ThemeID     string                 `json:"theme_id"`
		}
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		switch command.Op {
		case "scheme":
			a.qtScheme = command.Scheme
			a.applySystemScheme()
		case "export":
			return a.openExportDialog(command.Appearance, command.ThemeID)
		case "preview_preferences":
			if !validPreferences(command.Preferences) {
				return false
			}
			if a.previewPreferences == nil || *a.previewPreferences != command.Preferences {
				p := command.Preferences
				a.previewSnapshot = a.state.Preview(p)
				a.previewPreferences = &p
			}
		case "clear_preview":
			a.previewPreferences = nil
			a.previewSnapshot = appearance.Snapshot{}
		case "preferences":
			if a.mutationBusy || a.exportDialogVisible || !validPreferences(command.Preferences) {
				return false
			}
			a.mutationBusy = true
			a.operationID++
			a.operationError = ""
			a.publish()
			a.startMutation(a.operationID, command.Op, command.Preferences, "", "", "")
			return true
		case "copy_directory":
			qt.QGuiApplication_Clipboard().SetText(a.directory)
		case "help":
			return a.helpOpener != nil && a.helpOpener()
		default:
			return false
		}
		a.publish()
		return true
	})

	engine.RootContext().SetContextProperty("appearanceStateModel", a.model.QObject)
	object := component.Create(engine.RootContext())
	if object == nil {
		a.Delete()
		return nil, fmt.Errorf("create active appearance object: see Qt errors above")
	}
	object.SetParent(engine.RootContext().QObject)
	engine.RootContext().SetContextProperty("activeAppearance", object)
	a.watchChanges()
	a.watchSystemScheme()
	return a, nil
}

func (a *Adapter) startMutation(
	id uint64, op string, prefs appearance.Preferences,
	selectedAppearance theme.Appearance, selectedID, targetPath string,
) {
	a.worker.Add(1)
	go func() {
		defer a.worker.Done()
		var err error
		switch op {
		case "preferences":
			err = a.state.SetPreferences(prefs)
		case "prepare_export":
			err = a.state.EnsureDirectory()
		case "export":
			entry, ok := a.state.SelectedTheme(selectedAppearance, selectedID)
			if !ok || entry.ID != selectedID {
				err = errors.New("the selected theme changed; open Export again")
			} else {
				err = a.state.EnsureDirectory()
				if err == nil {
					err = writeOriginal(targetPath, entry.Original)
				}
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
			if err != nil {
				a.operationError = err.Error()
				if op == "export" || op == "prepare_export" {
					a.publishExportFailure(err)
				}
			}
			if a.hasPendingScheme {
				a.state.SetScheme(a.pendingScheme)
				a.invalidatePreview()
				a.hasPendingScheme = false
			}
			a.confirmed = a.state.Snapshot()
			a.refreshThemes()
			a.refreshProblems()
			if a.pendingCatalogRefresh {
				a.invalidatePreview()
				a.pendingCatalogRefresh = false
			}
			a.publish()
			if err == nil && op == "prepare_export" {
				a.showExportDialog(selectedAppearance, selectedID)
			}
		})
	}()
}

func writeOriginal(path, original string) error {
	if path == "" {
		return errors.New("choose a file to export the theme")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create theme export directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return fmt.Errorf("open theme export file: %w", err)
	}
	info, statErr := file.Stat()
	if statErr == nil && !info.Mode().IsRegular() {
		statErr = errors.New("theme export target is not a regular file")
	}
	if statErr == nil {
		_, statErr = io.WriteString(file, original)
	}
	if statErr == nil {
		statErr = file.Sync()
	}
	closeErr := file.Close()
	return errors.Join(statErr, closeErr)
}

func (a *Adapter) watchChanges() {
	changes := a.state.Changes()
	a.worker.Add(1)
	go func() {
		defer a.worker.Done()
		for {
			select {
			case <-a.watchStop:
				return
			case _, ok := <-changes:
				if !ok {
					return
				}
				mainthread.Start(func() {
					if a.stopped {
						return
					}
					if a.mutationBusy {
						a.pendingCatalogRefresh = true
						return
					}
					a.confirmed = a.state.Snapshot()
					a.refreshThemes()
					a.refreshProblems()
					a.invalidatePreview()
					a.publish()
				})
			}
		}
	}()
}

func (a *Adapter) invalidatePreview() {
	if a.previewPreferences == nil {
		return
	}
	a.previewSnapshot = a.state.Preview(*a.previewPreferences)
}

// SetHelpOpener connects the theme help control to the product browser owner.
func (a *Adapter) SetHelpOpener(open func() bool) { a.helpOpener = open }

// SetNotifications supplies the application event publisher and reports the
// current appearance fallback/error once, followed by later state transitions.
func (a *Adapter) SetNotifications(p notifications.Publisher) {
	a.notifications = p
	a.publishAppearanceState()
}

func (a *Adapter) publishAppearanceState() {
	snapshot := a.confirmed
	if a.hasPendingScheme || snapshot.Error == "" && snapshot.Preferences.Mode == appearance.System &&
		snapshot.Scheme == appearance.UnknownScheme && !a.portalReady {
		return
	}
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

func (a *Adapter) publishExportFailure(err error) {
	if err == nil || a.notifications == nil {
		return
	}
	a.notifications.Create(notifications.Message{
		Source: "appearance", Group: "export", Severity: notifications.Error,
		Title: "Could not export the theme", SessionDetails: err.Error(),
		Actions: []notifications.Action{{
			ID: "appearance-settings", Label: "Open Appearance Settings",
			Kind: "settings", Section: "appearance", Enabled: true,
		}},
	})
}

func (a *Adapter) palette(s appearance.Snapshot) paletteValue {
	return paletteValue{
		Preferences: s.Preferences, ActiveID: s.ActiveID, Name: s.Name, Appearance: s.Appearance,
		FallbackReason: s.FallbackReason, Error: s.Error, Roles: rolesFor(s.Roles),
		LightSelected: optionByID(a.lightThemes, s.Preferences.LightID, a.lightSelected),
		DarkSelected:  optionByID(a.darkThemes, s.Preferences.DarkID, a.darkSelected),
		LightStatus:   s.LightStatus, DarkStatus: s.DarkStatus,
	}
}

func optionByID(options []themeOption, id string, retained *themeOption) *themeOption {
	for i := range options {
		if options[i].ID == id {
			return &options[i]
		}
	}
	if retained != nil && retained.ID == id {
		return retained
	}
	return nil
}

func rolesFor(source theme.Roles) rolesValue {
	s := source
	roles := rolesValue{
		Original: s.Original, ImproveContrast: s.ImproveContrast,
		Surfaces: make(map[string]colorValue, 30), Foregrounds: make([]foregroundValue, 0, len(s.Foregrounds)),
	}
	surfaces := s.Surfaces
	for name, color := range map[string]theme.Color{
		"b0": surfaces.B0, "b1": surfaces.B1, "selected": surfaces.Selected,
		"root_0": surfaces.RootStops[0], "root_25": surfaces.RootStops[1],
		"root_50": surfaces.RootStops[2], "root_70": surfaces.RootStops[3], "root_100": surfaces.RootStops[4],
		"hover": surfaces.Hover, "press": surfaces.Press, "field": surfaces.Field, "button": surfaces.Button,
		"separator": surfaces.Separator, "border": surfaces.Border, "hover_border": surfaces.HoverBorder,
		"disabled_border": surfaces.DisabledBorder, "disabled_track": surfaces.DisabledTrack, "track": surfaces.Track,
		"scrollbar": surfaces.Scrollbar, "scrollbar_hover": surfaces.ScrollbarHover,
		"scrollbar_pressed": surfaces.ScrollbarPressed,
		"scrim":             surfaces.Scrim, "selection": surfaces.Selection, "checked": surfaces.Checked,
	} {
		roles.Surfaces[name] = colorJSON(color)
	}
	for i, color := range surfaces.Tags {
		roles.Surfaces[fmt.Sprintf("tag_%d", i)] = colorJSON(color)
	}
	for _, f := range s.Foregrounds {
		d := f.Diagnostic
		roles.Foregrounds = append(roles.Foregrounds, foregroundValue{
			Name: f.Name, Original: colorJSON(f.Original), Effective: colorJSON(f.Effective), Contexts: f.Contexts,
			Diagnostic: diagnosticValue{
				Minimum: d.Minimum, Target: d.Target, Passing: d.Passing, Changed: d.Changed,
				Worst: sampleValue{Context: d.Worst.Context, Y: d.Worst.Y, Color: colorJSON(d.Worst.Color)},
			},
		})
	}
	return roles
}

func (a *Adapter) snapshot() payload {
	s := a.confirmed
	roles := rolesFor(s.Roles)
	var preview *paletteValue
	if a.previewPreferences != nil {
		value := a.palette(a.previewSnapshot)
		preview = &value
	}
	return payload{
		Preview: preview, Preferences: s.Preferences, Scheme: s.Scheme, ActiveID: s.ActiveID, Name: s.Name,
		Appearance: s.Appearance, FallbackReason: s.FallbackReason, Error: s.Error, Roles: roles,
		LightThemes: a.lightThemes, DarkThemes: a.darkThemes,
		LightSelected: a.lightSelected, DarkSelected: a.darkSelected,
		LightStatus: s.LightStatus, DarkStatus: s.DarkStatus,
		Problems: a.problems, Directory: a.directory,
		ExportDialogVisible: a.exportDialogVisible, ExportAppearance: a.exportAppearance,
		ExportID: a.exportID, ExportDirectory: a.exportDirectory, ExportFile: a.exportFile,
		MutationBusy: a.mutationBusy, OperationID: a.operationID, CompletedID: a.completedID,
		OperationSuccess: a.operationSuccess, OperationError: a.operationError,
	}
}

func colorJSON(c theme.Color) colorValue { return colorValue{R: c.R, G: c.G, B: c.B, A: c.A} }

func themeOptions(entries []theme.Entry) []themeOption {
	options := make([]themeOption, 0, len(entries))
	for _, entry := range entries {
		options = append(options, themeOptionFor(entry))
	}
	return options
}

func selectedThemeOption(state *appearance.State, slot theme.Appearance) *themeOption {
	entry, ok := state.Selected(slot)
	if !ok {
		return nil
	}
	option := themeOptionFor(entry)
	return &option
}

func themeOptionFor(entry theme.Entry) themeOption {
	return themeOption{
		ID: entry.ID, Name: entry.Name, Author: entry.Author, AuthorUsername: entry.AuthorUsername,
		Appearance: entry.Appearance,
		Background: rgbHex(entry.Colors.Background), BackgroundSecondary: rgbHex(entry.Colors.BackgroundSecondary),
		Text: rgbHex(entry.Colors.Text), Selection: rgbHex(entry.Colors.Selection),
	}
}

func rgbHex(c theme.RGB) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

func (a *Adapter) refreshThemes() {
	a.lightThemes = themeOptions(a.state.Themes(theme.Light))
	a.darkThemes = themeOptions(a.state.Themes(theme.Dark))
	a.lightSelected = selectedThemeOption(a.state, theme.Light)
	a.darkSelected = selectedThemeOption(a.state, theme.Dark)
}

func (a *Adapter) refreshProblems() {
	problems := a.state.Problems()
	a.problems = make([]problemValue, 0, len(problems))
	for _, problem := range problems {
		a.problems = append(a.problems, problemValue{Path: problem.Path, Message: problem.Message})
	}
}

// Stop joins storage and change delivery before closing the domain state.
func (a *Adapter) Stop() {
	if a.stopped {
		return
	}
	a.stopped = true
	if a.exportDialog != nil {
		a.exportDialog.Reject()
	}
	close(a.watchStop)
	if a.schemeCancel != nil {
		a.schemeCancel()
	}
	a.worker.Wait()
	if err := a.state.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "Could not close appearance state: %s\n", err)
	}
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

// Delete releases Qt model resources after the engine and its consumers are gone.
func (a *Adapter) Delete() {
	a.Stop()
	if a.exportDialog != nil {
		runtime.SetFinalizer(a.exportDialog, nil)
		a.exportDialog.Delete()
	}
	runtime.SetFinalizer(a.model, nil)
	runtime.SetFinalizer(a.root, nil)
	a.model.Delete()
	a.root.Delete()
}
