package product

import (
	"encoding/json"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
)

type restartableChoice struct {
	contextName        string
	choices            any
	snapshot           func(bool, string) any
	validate           func(string) error
	unchanged          func(string) bool
	save               func(string) error
	restartRequired    func() bool
	restartRequiredErr error
	restart            func() error
	report             func(error)
}

func installRestartableChoice(engine *qml.QQmlApplicationEngine, choice restartableChoice) func() {
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	const choicesRole = commandRole + 1
	catalogJSON, _ := json.Marshal(choice.choices)
	catalog := string(catalogJSON)
	model := qt.NewQAbstractListModel2(engine.QObject)
	var workers sync.WaitGroup
	var stopped atomic.Bool
	busy := false
	operationError := ""
	publish := func() {
		parent := qt.NewQModelIndex()
		defer parent.Delete()
		index := model.Index(0, 0, parent)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		model.DataChanged2(index, index, []int{snapshotRole})
	}
	report := func(err error) {
		operationError = err.Error()
		choice.report(err)
	}
	model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{
			snapshotRole: []byte("snapshot"), commandRole: []byte("command"), choicesRole: []byte("choices"),
		}
	})
	model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 {
			return qt.NewQVariant()
		}
		if role == choicesRole {
			return qt.NewQVariant14(catalog)
		}
		if role != snapshotRole {
			return qt.NewQVariant()
		}
		encoded, _ := json.Marshal(choice.snapshot(busy, operationError))
		return qt.NewQVariant14(string(encoded))
	})
	model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if stopped.Load() || busy || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Action string `json:"action"`
			Code   string `json:"code"`
		}
		if err := json.Unmarshal([]byte(value.ToString()), &command); err != nil {
			return false
		}
		switch command.Action {
		case "save":
			if err := choice.validate(command.Code); err != nil {
				report(err)
				publish()
				return true
			}
			if choice.unchanged(command.Code) {
				return true
			}
			busy = true
			operationError = ""
			publish()
			workers.Add(1)
			go func() {
				defer workers.Done()
				saveErr := choice.save(command.Code)
				mainthread.Start(func() {
					if stopped.Load() {
						return
					}
					busy = false
					if saveErr != nil {
						report(saveErr)
					}
					publish()
				})
			}()
			return true
		case "restart":
			var err error
			if !choice.restartRequired() {
				err = choice.restartRequiredErr
			} else if choice.restart == nil {
				err = errors.New("restart is not available; quit and start runix again")
			} else {
				err = choice.restart()
				if err == nil {
					busy = true
					publish()
					qt.QCoreApplication_Quit()
					return true
				}
			}
			if err != nil {
				report(err)
			}
			publish()
			return true
		default:
			return false
		}
	})
	engine.RootContext().SetContextProperty(choice.contextName, model.QObject)
	return func() {
		stopped.Store(true)
		workers.Wait()
	}
}
