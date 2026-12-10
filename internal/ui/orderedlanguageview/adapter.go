// Package orderedlanguageview bridges canonical preference operations to the ordered editor.
package orderedlanguageview

import (
	"encoding/json"
	"fmt"
	"runtime"

	"runix/internal/translationlanguage"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
)

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
)

type snapshot struct {
	Requests  uint64   `json:"requests"`
	Candidate []string `json:"candidate"`
}

// Adapter applies whole-list operations through the Qt-free language-policy API.
type Adapter struct {
	model   *qt.QAbstractListModel
	state   snapshot
	encoded string
	stopped bool
}

// Install exposes the operation model in one QML engine.
func Install(engine *qml.QQmlApplicationEngine, contextName string) (*Adapter, error) {
	if engine == nil || contextName == "" {
		return nil, fmt.Errorf("ordered language view requires an engine and context name")
	}
	adapter := &Adapter{model: qt.NewQAbstractListModel()}
	adapter.publish()
	adapter.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	adapter.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	adapter.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	adapter.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(adapter.encoded)
	})
	adapter.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if adapter.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Action  string   `json:"action"`
			ID      string   `json:"id"`
			Current []string `json:"current"`
			Index   int      `json:"index"`
		}
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		var candidate []string
		var err error
		switch command.Action {
		case "add":
			candidate, err = translationlanguage.AddPreference(command.Current, command.ID)
		case "remove":
			candidate, err = translationlanguage.RemovePreference(command.Current, command.ID)
		case "move":
			candidate, err = translationlanguage.MovePreference(command.Current, command.ID, command.Index)
		default:
			return false
		}
		if err != nil {
			return false
		}
		adapter.state.Requests++
		adapter.state.Candidate = candidate
		adapter.publish()
		parent := qt.NewQModelIndex()
		runtime.SetFinalizer(parent, nil)
		defer parent.Delete()
		modelIndex := adapter.model.Index(0, 0, parent)
		runtime.SetFinalizer(modelIndex, nil)
		defer modelIndex.Delete()
		adapter.model.DataChanged(modelIndex, modelIndex)
		return true
	})
	engine.RootContext().SetContextProperty(contextName, adapter.model.QObject)
	return adapter, nil
}

func (adapter *Adapter) publish() {
	encoded, _ := json.Marshal(adapter.state)
	adapter.encoded = string(encoded)
}

// Stop rejects commands while leaving the model alive for QML teardown.
func (adapter *Adapter) Stop() { adapter.stopped = true }

// Delete releases the model after its QML consumers have been destroyed.
func (adapter *Adapter) Delete() {
	adapter.Stop()
	runtime.SetFinalizer(adapter.model, nil)
	adapter.model.Delete()
}
