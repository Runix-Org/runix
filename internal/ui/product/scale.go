package product

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/notifications"
	"runix/internal/uiscale"
)

// ScaleOptions carries committed scale and the process owner's persistence and restart operations.
type ScaleOptions struct {
	Percent          float64
	EffectivePercent float64
	LoadError        error
	Save             func(int) error
	Restart          func() error
}

type scaleSnapshot struct {
	Percent          float64 `json:"percent"`
	EffectivePercent float64 `json:"effective_percent"`
	RestartRequired  bool    `json:"restart_required"`
	Error            string  `json:"error"`
	Busy             bool    `json:"busy"`
}

func (s *scaleSnapshot) commit(percent int) {
	s.Percent = float64(percent)
	s.RestartRequired = s.Percent != s.EffectivePercent
}

func installScale(engine *qml.QQmlApplicationEngine, options ScaleOptions, publisher notifications.Publisher) func() {
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	model := qt.NewQAbstractListModel2(engine.QObject)
	state := scaleSnapshot{Percent: options.Percent, EffectivePercent: options.EffectivePercent}
	state.RestartRequired = state.Percent != state.EffectivePercent
	var workers sync.WaitGroup
	var stopped atomic.Bool
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			stopped.Store(true)
			workers.Wait()
		})
	}
	report := func(err error) {
		state.Error = err.Error()
		fmt.Fprintf(os.Stderr, "Interface scale: %v\n", err)
		publisher.Create(notifications.Message{
			Source: "appearance", Group: "scale", Severity: notifications.Warning,
			Title: "Could not change interface scale", SessionDetails: err.Error(),
		})
	}
	publish := func() {
		parent := qt.NewQModelIndex()
		defer parent.Delete()
		changed := model.Index(0, 0, parent)
		runtime.SetFinalizer(changed, nil)
		defer changed.Delete()
		model.DataChanged(changed, changed)
	}
	if options.LoadError != nil {
		report(options.LoadError)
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
		encoded, _ := json.Marshal(state)
		return qt.NewQVariant14(string(encoded))
	})
	model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if stopped.Load() || state.Busy || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Action  string `json:"action"`
			Percent int    `json:"percent"`
		}
		err := json.Unmarshal([]byte(value.ToString()), &command)
		if err == nil {
			switch command.Action {
			case "save":
				err = uiscale.Validate(command.Percent)
				if err == nil && options.Save == nil {
					err = fmt.Errorf("interface scale persistence is unavailable")
				}
				if err == nil {
					state.Error = ""
					state.Busy = true
					publish()
					workers.Add(1)
					go func(percent int) {
						defer workers.Done()
						saveErr := options.Save(percent)
						mainthread.Start(func() {
							if stopped.Load() {
								return
							}
							state.Busy = false
							if saveErr != nil {
								report(saveErr)
							} else {
								state.commit(percent)
								state.Error = ""
							}
							publish()
						})
					}(command.Percent)
					return true
				}
			case "restart":
				if !state.RestartRequired {
					err = fmt.Errorf("interface scale restart is not required")
				} else if options.Restart == nil {
					err = fmt.Errorf("interface scale restart is unavailable")
				} else {
					err = options.Restart()
					if err == nil {
						state.Busy = true
					}
				}
			default:
				err = fmt.Errorf("unknown interface scale action")
			}
		}
		if err != nil {
			report(err)
		} else {
			state.Error = ""
		}
		publish()
		if command.Action == "restart" && err == nil {
			qt.QCoreApplication_Quit()
		}
		return true
	})
	engine.RootContext().SetContextProperty("interfaceScaleState", model.QObject)
	return stop
}
