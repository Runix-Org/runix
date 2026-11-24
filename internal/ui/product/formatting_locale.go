package product

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
	"runix/internal/ui/localeformat"
)

func installFormattingLocale(engine *qml.QQmlApplicationEngine, policy *formattinglocale.Controller,
	catalog *formattinglocale.Catalog, restart func() error, publisher notifications.Publisher,
) func() {
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	model := qt.NewQAbstractListModel2(engine.QObject)
	var workers sync.WaitGroup
	var stopped atomic.Bool
	busy := false
	operationError := ""
	choices := catalog.Choices()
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
			Source: "formatting-locale", Group: "settings", Severity: notifications.Warning,
			Title: "Could not change formatting locale", SessionDetails: err.Error(),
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
		state := policy.Snapshot()
		running := localeformat.New(policy.Effective())
		sampleDate := time.Date(2026, time.July, 9, 17, 8, 6, 0, time.FixedZone("sample", 5*3600+30*60))
		preview := struct {
			Date     string `json:"date"`
			DateTime string `json:"date_time"`
			Number   string `json:"number"`
			Percent  string `json:"percent"`
		}{
			running.Date(sampleDate), running.DateTime(sampleDate, true),
			running.Number(12345.678, 2), running.Percent(.256, 1),
		}
		running.Close()
		committedPolicy := policy.Effective()
		if state.Committed != state.Effective {
			committedPolicy, _ = policy.Preview(state.Committed)
		}
		selected := localeformat.New(committedPolicy)
		selectedPreview := struct {
			Date     string `json:"date"`
			DateTime string `json:"date_time"`
			Number   string `json:"number"`
			Percent  string `json:"percent"`
		}{
			selected.Date(sampleDate), selected.DateTime(sampleDate, true),
			selected.Number(12345.678, 2), selected.Percent(.256, 1),
		}
		selected.Close()
		response := struct {
			formattinglocale.Snapshot
			Choices        []formattinglocale.Choice `json:"choices"`
			Pending        bool                      `json:"pending"`
			OperationError string                    `json:"operation_error"`
			Preview        any                       `json:"preview"`
			RunningPreview any                       `json:"running_preview"`
		}{policy.Snapshot(), choices, busy, operationError, selectedPreview, preview}
		encoded, _ := json.Marshal(response)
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
			if err = catalog.Validate(command.Code); err != nil {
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
				err = fmt.Errorf("formatting locale restart is not required")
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
	engine.RootContext().SetContextProperty("formattingLocaleState", model.QObject)
	return func() { stopped.Store(true); workers.Wait() }
}
