package product

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/contentlanguage"
	"runix/internal/notifications"
)

func installContentLanguage(engine *qml.QQmlApplicationEngine, policy *contentlanguage.Controller,
	restart func() error, publisher notifications.Publisher,
) func() {
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	model := qt.NewQAbstractListModel2(engine.QObject)
	var workers sync.WaitGroup
	var stopped atomic.Bool
	busy := false
	operationError := ""
	choices := contentlanguage.Choices()
	publish := func() {
		parent := qt.NewQModelIndex()
		defer parent.Delete()
		index := model.Index(0, 0, parent)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		model.DataChanged(index, index)
	}
	report := func(err error) {
		operationError = err.Error()
		publisher.Create(notifications.Message{
			Source: "content-language", Group: "settings", Severity: notifications.Warning,
			Title: "Could not change content language", SessionDetails: err.Error(),
		})
	}
	model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		state := struct {
			contentlanguage.Snapshot
			Choices        []contentlanguage.Choice `json:"choices"`
			Pending        bool                     `json:"pending"`
			OperationError string                   `json:"operation_error"`
		}{policy.Snapshot(), choices, busy, operationError}
		encoded, _ := json.Marshal(state)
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
		err := json.Unmarshal([]byte(value.ToString()), &command)
		if err != nil {
			return false
		}
		switch command.Action {
		case "save":
			if err = contentlanguage.Validate(command.Code); err != nil {
				break
			}
			state := policy.Snapshot()
			if !state.Invalid && command.Code == state.Committed {
				return true
			}
			busy = true
			operationError = ""
			publish()
			workers.Add(1)
			go func() {
				defer workers.Done()
				saveErr := policy.Save(command.Code)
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
			if !policy.Snapshot().RestartRequired {
				err = fmt.Errorf("content language restart is not required")
			} else if restart == nil {
				err = fmt.Errorf("restart is not available; quit and start runix again")
			} else {
				err = restart()
				if err == nil {
					busy = true
					publish()
					qt.QCoreApplication_Quit()
					return true
				}
			}
		default:
			return false
		}
		if err != nil {
			report(err)
		}
		publish()
		return true
	})
	engine.RootContext().SetContextProperty("contentLanguageState", model.QObject)
	return func() {
		stopped.Store(true)
		workers.Wait()
	}
}
