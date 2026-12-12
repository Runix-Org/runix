// Package searchview adapts Go search snapshots to GUI-thread Qt models.
package searchview

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"time"

	"runix/internal/launchable"
	"runix/internal/search"
	"runix/internal/ui/icons"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/ui/qmlasset"
)

//go:embed ResultList.qml.gz
var documentGzip string

var document = qmlasset.MustDecode("ResultList.qml", documentGzip)

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
	idRole
	titleRole
	subtitleRole
	iconRole
	typeRole
	sectionRole
	pinnedRole
	aliasRole
	aliasRangeRole
	titleRangeRole
)

type snapshot struct {
	Generation        uint64       `json:"generation"`
	AppliedGeneration uint64       `json:"applied_generation"`
	Query             string       `json:"query"`
	SessionID         string       `json:"session_id"`
	Scope             string       `json:"scope"`
	QueryRevision     uint64       `json:"query_revision"`
	RowsRevision      uint64       `json:"rows_revision"`
	RevealRevision    uint64       `json:"reveal_revision"`
	RowIDs            []string     `json:"row_ids"`
	Loading           bool         `json:"loading"`
	Count             int          `json:"count"`
	SelectedIndex     int          `json:"selected_index"`
	SelectedID        string       `json:"selected_id"`
	SelectedProvider  string       `json:"selected_provider"`
	SelectedCommand   string       `json:"selected_command"`
	SelectedPinned    bool         `json:"selected_pinned"`
	SelectedLabel     string       `json:"selected_label"`
	PrimaryAction     string       `json:"primary_action"`
	ExactAliasID      string       `json:"exact_alias_id"`
	ActivatedID       string       `json:"activated_id"`
	ReceivedMS        int64        `json:"received_ms"`
	AppliedMS         int64        `json:"applied_ms"`
	LatencyMS         float64      `json:"latency_ms"`
	Work              search.Stats `json:"work"`
	Icons             icons.Stats  `json:"icons"`
	ActivationEnabled bool         `json:"activation_enabled"`
}

// Activation captures the accepted Root Search projection before invoking a consumer.
type Activation struct {
	Record                            search.Record
	Query                             string
	QueryRevision, ProjectionRevision uint64
	Scope                             launchable.Scope
}

type rangeJSON struct{ title, alias string }

type collectionSession struct {
	query    string
	selected string
	index    int
	scope    string
}

// Adapter owns models and the search controller. All methods run on the GUI thread.
type Adapter struct {
	state        *qt.QAbstractListModel
	rows         *qt.QAbstractListModel
	root         *qt.QModelIndex
	controller   *search.Controller
	records      []search.Record
	ranges       []rangeJSON
	rowPositions map[string]int
	value        snapshot
	activate     func(Activation)
	selected     func(string)
	stopped      bool
	revealID     string
	icons        *icons.Source
	sessions     map[string]collectionSession
	scopeChanged func(launchable.Scope)
}

func (a *Adapter) PruneIneligible(catalog *launchable.Catalog) bool {
	if a.stopped || catalog == nil {
		return false
	}
	selected, previous := a.value.SelectedID, a.value.SelectedIndex
	var eligible []search.Record
	changed := false
	for index, record := range a.records {
		identity, err := launchable.ParseIdentity(record.ID)
		if err != nil || !catalog.Eligible(collectionScope(a.value.Scope), identity) {
			if !changed {
				eligible = make([]search.Record, 0, len(a.records)-1)
				eligible = append(eligible, a.records[:index]...)
			}
			changed = true
			continue
		}
		if changed {
			eligible = append(eligible, record)
		}
	}
	if !changed {
		return false
	}
	// This accepted query invalidates old completions and refreshes the projection.
	a.value.Generation = a.controller.Submit(a.value.Query)
	a.value.Loading = true
	a.value.ExactAliasID = ""
	a.value.RowsRevision++
	a.publish()
	a.updateRows(eligible)
	a.value.SelectedID = selected
	a.selectRow(refreshIndex(a.records, selected, previous))
	a.value.Count = len(a.records)
	a.value.AppliedGeneration = 0
	a.value.RowIDs = a.value.RowIDs[:0]
	a.publish()
	return true
}

// Install exposes searchState, searchRows and the embedded resultListComponent.
func Install(
	engine *qml.QQmlApplicationEngine, find search.Find, activate func(Activation), source *icons.Source,
) (*Adapter, error) {
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/searchview/ResultList.qml")
	defer url.Delete()
	component.SetData(document, url)
	if !component.IsReady() {
		return nil, fmt.Errorf("load result list: %s", component.ErrorString())
	}
	a := &Adapter{
		state: qt.NewQAbstractListModel(), rows: qt.NewQAbstractListModel(),
		root: qt.NewQModelIndex(), activate: activate,
		value: snapshot{SelectedIndex: -1, ActivationEnabled: activate != nil},
		icons: source,
	}
	if find == nil {
		find = func(context.Context, string) []search.Record { return nil }
	}
	a.controller = search.NewController(find, mainthread.Start, a.apply)
	a.state.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	a.state.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.state.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.state.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		a.value.Work = a.controller.Stats()
		a.value.Icons = a.icons.Stats()
		data, _ := json.Marshal(a.value) // Fixed fields contain only JSON-supported types.
		return qt.NewQVariant14(string(data))
	})
	a.state.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Op         string `json:"op"`
			Text       string `json:"text"`
			Scope      string `json:"scope"`
			Index      int    `json:"index"`
			ID         string `json:"id"`
			Generation uint64 `json:"generation"`
		}
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		switch command.Op {
		case "session":
			return a.switchSession(command.ID, command.Scope)
		case "retire-session":
			delete(a.sessions, command.ID)
			if a.value.SessionID == command.ID {
				a.value.SessionID = ""
			}
			return true
		case "reset":
			a.Reset()
			return true
		case "query":
			if !a.changeQuery(command.Text) {
				return true
			}
			a.value.Generation = a.controller.Submit(command.Text)
			a.value.ReceivedMS = time.Now().UnixMilli()
		case "select":
			if a.value.Loading || command.Index < 0 || command.Index >= len(a.records) {
				return false
			}
			a.value.RevealRevision++
			a.selectRow(command.Index)
		case "activate":
			if !a.activateTarget(command.ID, command.Generation) {
				return false
			}
		case "icons-refresh", "icons-theme":
			a.icons.Refresh(command.Op == "icons-theme")
			a.resetRows()
		case "icons-stats":
		default:
			return false
		}
		a.publish()
		return true
	})
	a.rows.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return len(a.records)
	})
	a.rows.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{
			idRole: []byte("recordID"), titleRole: []byte("title"),
			subtitleRole: []byte("subtitle"), typeRole: []byte("type"),
			iconRole: []byte("iconSource"), sectionRole: []byte("homeSection"), pinnedRole: []byte("pinned"),
			aliasRole: []byte("userAlias"), aliasRangeRole: []byte("aliasRanges"),
			titleRangeRole: []byte("titleRanges"),
		}
	})
	a.rows.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() < 0 || index.Row() >= len(a.records) {
			return qt.NewQVariant()
		}
		record := a.records[index.Row()]
		switch role {
		case idRole:
			return qt.NewQVariant14(record.ID)
		case titleRole:
			return qt.NewQVariant14(record.Title)
		case subtitleRole:
			return qt.NewQVariant14(record.Subtitle)
		case typeRole:
			return qt.NewQVariant14(record.Type)
		case iconRole:
			return qt.NewQVariant14(a.icons.URL(record.IconName, record.IconPath))
		case sectionRole:
			return qt.NewQVariant14(record.Section)
		case pinnedRole:
			return qt.NewQVariant8(record.Pinned)
		case aliasRole:
			return qt.NewQVariant14(record.Alias)
		case aliasRangeRole:
			return qt.NewQVariant14(a.ranges[index.Row()].alias)
		case titleRangeRole:
			return qt.NewQVariant14(a.ranges[index.Row()].title)
		default:
			return qt.NewQVariant()
		}
	})
	engine.RootContext().SetContextProperty("searchState", a.state.QObject)
	engine.RootContext().SetContextProperty("searchRows", a.rows.QObject)
	engine.RootContext().SetContextProperty("resultListComponent", component.QObject)
	a.value.Loading = true
	a.value.Generation = a.controller.Submit("")
	return a, nil
}

func displayID(record search.Record) string {
	if record.DisplayID != "" {
		return record.DisplayID
	}
	return record.ID
}

func (a *Adapter) selectRow(index int) {
	a.value.SelectedIndex = index
	a.value.SelectedID = ""
	a.value.SelectedLabel = ""
	a.value.PrimaryAction = ""
	a.value.SelectedProvider = ""
	a.value.SelectedCommand = ""
	a.value.SelectedPinned = false
	if index >= 0 {
		a.value.SelectedID = a.records[index].ID
		a.value.SelectedLabel = displayID(a.records[index])
		a.value.PrimaryAction = a.records[index].PrimaryAction
		a.value.SelectedPinned = a.records[index].Pinned
		if identity, err := launchable.ParseIdentity(a.records[index].ID); err == nil {
			a.value.SelectedProvider = identity.ProviderID
			if identity.ProviderID == "runix" {
				a.value.SelectedCommand = identity.ItemID
			}
		}
	}
	if a.selected != nil {
		a.selected(a.value.SelectedID)
	}
}

func exactAliasID(records []search.Record) string {
	for _, record := range records {
		if record.AliasMatch == search.ExactAliasMatch {
			return record.ID
		}
	}
	return ""
}

func refreshIndex(records []search.Record, selected string, previous int) int {
	for row, record := range records {
		if record.ID == selected {
			return row
		}
	}
	if previous >= len(records) {
		previous = len(records) - 1
	}
	if previous < 0 && len(records) > 0 {
		return 0
	}
	return previous
}

// changeQuery compares committed text, not its normalized search representation.
func (a *Adapter) changeQuery(text string) bool {
	if text == a.value.Query {
		return false
	}
	a.value.ExactAliasID = ""
	a.value.Query = text
	a.value.QueryRevision++
	a.value.Loading = true
	a.revealID = ""
	a.selectRow(-1)
	return true
}

func (a *Adapter) refreshRowData(first, last int, roles []int) {
	if first > last {
		return
	}
	top := a.rows.Index(first, 0, a.root)
	bottom := a.rows.Index(last, 0, a.root)
	runtime.SetFinalizer(top, nil)
	runtime.SetFinalizer(bottom, nil)
	defer top.Delete()
	defer bottom.Delete()
	a.rows.DataChanged2(top, bottom, roles)
}

func (a *Adapter) resetRows() {
	a.refreshRowData(0, len(a.records)-1, []int{iconRole})
}

// updateRows retains surviving delegates and their artwork across query snapshots.
func (a *Adapter) updateRows(records []search.Record) {
	if a.rowPositions == nil {
		a.rowPositions = make(map[string]int, len(records))
	}
	clear(a.rowPositions)
	for index, record := range records {
		a.rowPositions[record.ID] = index
	}
	for end := len(a.records); end > 0; {
		last := end - 1
		if _, exists := a.rowPositions[a.records[last].ID]; exists {
			end--
			continue
		}
		first := last
		for first > 0 {
			if _, exists := a.rowPositions[a.records[first-1].ID]; exists {
				break
			}
			first--
		}
		a.rows.BeginRemoveRows(a.root, first, last)
		a.records = slices.Delete(a.records, first, end)
		a.ranges = slices.Delete(a.ranges, first, end)
		a.rows.EndRemoveRows()
		end = first
	}
	// Positions are maintained only for surviving rows; new rows arrive in final order.
	clear(a.rowPositions)
	for index, record := range a.records {
		a.rowPositions[record.ID] = index
	}
	if additional := len(records) - len(a.records); additional > 0 {
		a.records = slices.Grow(a.records, additional)
		a.ranges = slices.Grow(a.ranges, additional)
	}
	for index, record := range records {
		ranges := rangeJSON{title: encodeRanges(record.TitleRanges), alias: encodeRanges(record.AliasRanges)}
		position, exists := a.rowPositions[record.ID]
		if !exists {
			a.rows.BeginInsertRows(a.root, index, index)
			a.records = slices.Insert(a.records, index, record)
			a.ranges = slices.Insert(a.ranges, index, ranges)
			a.rows.EndInsertRows()
		} else if position != index {
			a.rows.BeginMoveRows(a.root, position, position, a.root, index)
			moved, movedRanges := a.records[position], a.ranges[position]
			copy(a.records[index+1:position+1], a.records[index:position])
			copy(a.ranges[index+1:position+1], a.ranges[index:position])
			a.records[index], a.ranges[index] = moved, movedRanges
			a.rows.EndMoveRows()
		}
		if !exists || position != index {
			end := position
			if !exists {
				end = len(a.records) - 1
			}
			for current := index; current <= end; current++ {
				a.rowPositions[a.records[current].ID] = current
			}
		}
		old := a.records[index]
		oldRanges := a.ranges[index]
		a.records[index], a.ranges[index] = record, ranges
		oldValues := [...]string{
			old.Title, old.Subtitle, old.Type, old.Section, old.Alias,
			oldRanges.title, oldRanges.alias,
		}
		newValues := [...]string{
			record.Title, record.Subtitle, record.Type, record.Section, record.Alias,
			ranges.title, ranges.alias,
		}
		valueRoles := [...]int{
			titleRole, subtitleRole, typeRole, sectionRole, aliasRole,
			titleRangeRole, aliasRangeRole,
		}
		var changed [9]int
		roles := changed[:0]
		for field := range oldValues {
			if oldValues[field] != newValues[field] {
				roles = append(roles, valueRoles[field])
			}
		}
		if old.Pinned != record.Pinned {
			roles = append(roles, pinnedRole)
		}
		if old.IconName != record.IconName || old.IconPath != record.IconPath {
			roles = append(roles, iconRole)
		}
		if len(roles) > 0 {
			a.refreshRowData(index, index, roles)
		}
	}
}

func encodeRanges(ranges []search.TextRange) string {
	if len(ranges) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(ranges) // Integer-only range values cannot fail JSON encoding.
	return string(data)
}

func (a *Adapter) apply(update search.Update) {
	previousSection := ""
	if a.value.SelectedIndex >= 0 && a.value.SelectedIndex < len(a.records) {
		previousSection = a.records[a.value.SelectedIndex].Section
	}
	if a.stopped || update.Generation != a.value.Generation {
		return
	}
	selected := a.value.SelectedID
	previous := a.value.SelectedIndex
	a.value.ExactAliasID = ""
	a.value.RowsRevision++
	// Capture the identity-relative viewport before structural model notifications.
	a.publish()
	a.updateRows(update.Records)
	a.value.ExactAliasID = exactAliasID(update.Records)
	if cap(a.value.RowIDs) < len(a.records) {
		a.value.RowIDs = make([]string, len(a.records))
	} else {
		clear(a.value.RowIDs)
		a.value.RowIDs = a.value.RowIDs[:len(a.records)]
	}
	for index, record := range a.records {
		a.value.RowIDs[index] = record.ID
	}
	// Publish the coherent selection and projection after all row notifications.
	a.selectRow(refreshIndex(a.records, selected, previous))
	a.value.Loading = false
	a.value.Count = len(a.records)
	a.value.AppliedGeneration = update.Generation
	a.value.ReceivedMS = update.Received.UnixMilli()
	a.value.AppliedMS = time.Now().UnixMilli()
	a.value.LatencyMS = float64(time.Since(update.Received)) / float64(time.Millisecond)
	if a.revealID != "" && a.revealID == a.value.SelectedID &&
		(previous != a.value.SelectedIndex || previousSection != a.records[a.value.SelectedIndex].Section) {
		a.value.RevealRevision++
	}
	a.revealID = ""
	a.publish()
}

// CaptureTarget returns the exact currently selected displayed record without activating it.
func (a *Adapter) CaptureTarget(id string, generation uint64) (search.Record, bool) {
	if !a.value.ActivationEnabled || a.value.Loading || id == "" || id != a.value.SelectedID ||
		generation != a.value.AppliedGeneration || generation != a.value.Generation {
		return search.Record{}, false
	}
	for _, record := range a.records {
		if record.ID == id {
			return record, true
		}
	}
	return search.Record{}, false
}

func (a *Adapter) publish() {
	index := a.state.Index(0, 0, a.root)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.state.DataChanged(index, index)
}

// activateTarget validates the displayed projection before resolving an exact stable identity.
// Pointer callers capture both values at press time, never a recyclable delegate index.
func (a *Adapter) activateTarget(id string, generation uint64) bool {
	if a.activate == nil || !a.value.ActivationEnabled || a.value.Loading || id == "" ||
		generation != a.value.AppliedGeneration || generation != a.value.Generation {
		return false
	}
	for index, record := range a.records {
		if record.ID == id {
			captured := Activation{
				Record: record, Query: a.value.Query,
				QueryRevision: a.value.QueryRevision, ProjectionRevision: a.value.AppliedGeneration,
				Scope: collectionScope(a.value.Scope),
			}
			a.selectRow(index)
			a.value.ActivatedID = id
			a.activate(captured)
			return true
		}
	}
	return false
}

// SetSelectionHandler observes stable selection changes on the GUI thread.
func (a *Adapter) SetSelectionHandler(selected func(string)) {
	a.selected = selected
}

// SetSessionScopeHandler selects the immutable search input before a session submits work.
func (a *Adapter) SetSessionScopeHandler(changed func(launchable.Scope)) {
	a.scopeChanged = changed
}

func collectionScope(scope string) launchable.Scope {
	switch scope {
	case "applications":
		return launchable.ScopeApplications
	case "commands":
		return launchable.ScopeCommands
	case "shortcuts":
		return launchable.ScopeShortcuts
	case "all":
		return launchable.ScopeAll
	default:
		if len(scope) > len("shortcuts-group:") && scope[:len("shortcuts-group:")] == "shortcuts-group:" {
			return launchable.ShortcutGroupScope(scope[len("shortcuts-group:"):])
		}
		return launchable.ScopeAll
	}
}

// switchSession keeps only interaction state; all instances share the executable catalog and models.
func (a *Adapter) switchSession(id, scope string) bool {
	validScope := scope == "all" || scope == "applications" || scope == "commands" || scope == "shortcuts"
	if len(scope) > len("shortcuts-group:") && scope[:len("shortcuts-group:")] == "shortcuts-group:" {
		validScope = true
	}
	if id == "" || !validScope {
		return false
	}
	if id == a.value.SessionID {
		return scope == a.value.Scope
	}
	if saved, exists := a.sessions[id]; exists && saved.scope != scope {
		return false
	}
	if a.sessions == nil {
		a.sessions = make(map[string]collectionSession)
	}
	if a.value.SessionID != "" {
		a.sessions[a.value.SessionID] = collectionSession{
			query: a.value.Query, selected: a.value.SelectedID, index: a.value.SelectedIndex, scope: a.value.Scope,
		}
	}
	saved, exists := a.sessions[id]
	if !exists {
		saved = collectionSession{index: -1, scope: scope}
	}
	a.selectRow(-1)
	a.value.SessionID, a.value.Scope = id, scope
	a.value.Query, a.value.SelectedID, a.value.SelectedIndex = saved.query, saved.selected, saved.index
	a.value.QueryRevision++
	a.value.ExactAliasID = ""
	a.value.Loading = true
	a.revealID = ""
	if a.scopeChanged != nil {
		a.scopeChanged(collectionScope(scope))
	}
	a.value.Generation = a.controller.Submit(saved.query)
	a.value.ReceivedMS = time.Now().UnixMilli()
	a.publish()
	return true
}

// SetActivationEnabled changes submission availability without blocking navigation.
func (a *Adapter) SetActivationEnabled(enabled bool) {
	a.value.ActivationEnabled = enabled && a.activate != nil
	a.publish()
}

// Reset clears query and selection before the next window show.
func (a *Adapter) Reset() {
	a.selectRow(-1)
	a.value.Query = ""
	a.value.QueryRevision++
	a.revealID = ""
	a.value.Loading = true
	a.value.Generation = a.controller.Submit("")
	a.value.ReceivedMS = time.Now().UnixMilli()
	a.publish()
}

// RefreshCatalog reruns the current query after the owner publishes a new catalog.
// Existing rows remain visible but cannot be activated while the new projection applies.
func (a *Adapter) RefreshCatalog(invalidateIcons bool) {
	if a.stopped {
		return
	}
	if invalidateIcons {
		a.icons.Refresh(false)
		a.resetRows()
	}
	a.value.Loading = true
	a.value.Generation = a.controller.Submit(a.value.Query)
	a.value.ReceivedMS = time.Now().UnixMilli()
	a.publish()
}

// RefreshPreferences refreshes committed pins and reveals a selected item moved between home sections.
func (a *Adapter) RefreshPreferences(id string) {
	if id == a.value.SelectedID {
		a.revealID = id
	}
	a.RefreshCatalog(false)
}

// RefreshIcons invalidates icon URLs and asks the row model to resolve them again.
func (a *Adapter) RefreshIcons() {
	if a.stopped {
		return
	}
	a.icons.Refresh(false)
	a.resetRows()
	a.publish()
}

// Stop cancels and joins work. The GUI owner must drain callbacks before deleting QML.
func (a *Adapter) Stop() {
	if a.stopped {
		return
	}
	a.stopped = true
	a.controller.Stop()
}

// Delete releases models after the QML engine has been deleted.
func (a *Adapter) Delete() {
	a.Stop()
	a.root.Delete()
	a.rows.Delete()
	a.state.Delete()
}
