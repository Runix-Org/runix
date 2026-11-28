// Package choiceview exposes a searchable choice catalog to QML.
package choiceview

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"

	"runix/internal/choices"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
)

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
)

type snapshot struct {
	Generation string         `json:"generation"`
	Query      string         `json:"query"`
	Rows       []choices.Item `json:"rows"`
	ChosenID   string         `json:"chosen_id"`
	Commits    uint64         `json:"commits"`
}

// Adapter owns one GUI-thread model and validates every command against its catalog.
type Adapter struct {
	model   *qt.QAbstractListModel
	catalog *choices.Catalog
	choose  func(choices.Item)
	state   snapshot
	encoded string
	armed   bool
	stopped bool
}

// Install exposes the catalog at contextName. choose runs synchronously on the GUI thread.
func Install(engine *qml.QQmlApplicationEngine, contextName string, items []choices.Item,
	choose func(choices.Item),
) (*Adapter, error) {
	if engine == nil || contextName == "" {
		return nil, fmt.Errorf("choice view requires an engine and context name")
	}
	a := &Adapter{model: qt.NewQAbstractListModel(), catalog: choices.New(items), choose: choose}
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
	a.publishState("")
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Action     string `json:"action"`
			Query      string `json:"query"`
			ID         string `json:"id"`
			Generation string `json:"generation"`
		}
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		switch command.Action {
		case "filter":
			a.armed = true
			a.publishState(command.Query)
			return true
		case "choose":
			if !a.armed {
				return false
			}
			generation, err := strconv.ParseUint(command.Generation, 10, 64)
			if err != nil {
				return false
			}
			item, ok := a.catalog.Accept(command.ID, generation)
			if !ok {
				return false
			}
			visible := false
			for _, row := range a.state.Rows {
				if row.ID == command.ID && row.Available {
					visible = true
					break
				}
			}
			if !visible {
				return false
			}
			a.armed = false
			a.state.ChosenID = item.ID
			a.state.Commits++
			a.publishState(a.state.Query)
			if a.choose != nil {
				a.choose(item)
			}
			return true
		default:
			return false
		}
	})
	engine.RootContext().SetContextProperty(contextName, a.model.QObject)
	return a, nil
}

func (a *Adapter) publishState(query string) {
	generation := a.catalog.Generation()
	a.state.Generation = strconv.FormatUint(generation, 10)
	a.state.Query = query
	a.state.Rows = a.catalog.Filter(query)
	encoded, _ := json.Marshal(a.state)
	a.encoded = string(encoded)
	parent := qt.NewQModelIndex()
	runtime.SetFinalizer(parent, nil)
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

// Replace publishes a new catalog generation and clears the active filter.
func (a *Adapter) Replace(items []choices.Item) {
	if a.stopped {
		return
	}
	a.armed = false
	a.catalog.Replace(items)
	a.publishState("")
}

// Stop rejects commands while leaving the model alive for QML teardown.
func (a *Adapter) Stop() { a.stopped = true }

// Delete releases the model after its QML consumers have been destroyed.
func (a *Adapter) Delete() {
	a.Stop()
	runtime.SetFinalizer(a.model, nil)
	a.model.Delete()
}
