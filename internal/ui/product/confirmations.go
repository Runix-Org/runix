package product

import (
	"encoding/json"
	"runtime"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
)

// confirmationAdapter confines Qt access, admission and presentation to the GUI thread.
type confirmationAdapter struct {
	model     *qt.QAbstractListModel
	filter    *qt.QObject
	app       *qt.QApplication
	presenter *confirmation.Presenter
	visible   bool
	allowed   bool
	stopped   bool
	encoded   string
	currentID uint64
	held      map[int]bool
	opening   []int
	stop      chan struct{}
	done      chan struct{}
	once      sync.Once
}

type confirmationSnapshot struct {
	Active        bool                `json:"active"`
	ID            uint64              `json:"id"`
	Kind          confirmation.Kind   `json:"kind"`
	Title         string              `json:"title"`
	Message       string              `json:"message"`
	Information   string              `json:"information"`
	Icon          confirmation.Icon   `json:"icon"`
	CancelLabel   string              `json:"cancel_label"`
	ConfirmLabel  string              `json:"confirm_label"`
	InitialAction confirmation.Action `json:"initial_action"`
	OpeningKeys   []int               `json:"opening_keys"`
}

func installConfirmations(app *qt.QApplication, engine *qml.QQmlApplicationEngine,
	service *confirmation.Service,
) (*confirmationAdapter, error) {
	presenter, err := service.Attach()
	if err != nil {
		return nil, err
	}
	a := &confirmationAdapter{
		app: app, presenter: presenter, held: make(map[int]bool),
		stop: make(chan struct{}), done: make(chan struct{}),
		model: qt.NewQAbstractListModel2(engine.QObject), filter: qt.NewQObject2(engine.QObject),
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
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(a.encoded)
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Action  string `json:"action"`
			ID      uint64 `json:"id"`
			Outcome string `json:"outcome"`
			Visible bool   `json:"visible"`
			Allowed bool   `json:"allowed"`
		}
		if decodeErr := json.Unmarshal([]byte(value.ToString()), &command); decodeErr != nil {
			return false
		}
		switch command.Action {
		case "availability":
			a.visible, a.allowed = command.Visible, command.Allowed
			_, active := a.presenter.Current()
			a.presenter.SetVisible(a.visible && (a.allowed || active))
		case "resolve":
			var outcome confirmation.Outcome
			switch command.Outcome {
			case "confirmed":
				outcome = confirmation.Confirmed
			case "cancelled":
				outcome = confirmation.Cancelled
			case "dismissed":
				outcome = confirmation.Dismissed
			default:
				return false
			}
			a.presenter.Resolve(command.ID, outcome)
		default:
			return false
		}
		a.refresh()
		return true
	})
	a.filter.OnEventFilter(func(super func(*qt.QObject, *qt.QEvent) bool,
		watched *qt.QObject, event *qt.QEvent,
	) bool {
		if !a.stopped {
			switch event.Type() {
			case qt.QEvent__KeyPress, qt.QEvent__KeyRelease:
				key := qt.UnsafeNewQKeyEvent(event.UnsafePointer())
				if !key.IsAutoRepeat() {
					if event.Type() == qt.QEvent__KeyRelease {
						delete(a.held, key.Key())
					} else {
						a.held[key.Key()] = true
					}
				}
			case qt.QEvent__WindowDeactivate, qt.QEvent__ApplicationDeactivate:
				clear(a.held)
			}
		}
		return super(watched, event)
	})
	app.InstallEventFilter(a.filter)
	a.refresh()
	engine.RootContext().SetContextProperty("confirmationState", a.model.QObject)
	go func() {
		defer close(a.done)
		for {
			select {
			case <-a.stop:
				return
			case _, ok := <-presenter.Changes():
				if !ok {
					return
				}
				delivered := make(chan struct{})
				mainthread.Start(func() {
					if !a.stopped {
						a.refresh()
					}
					close(delivered)
				})
				select {
				case <-a.stop:
					return
				case <-delivered:
				}
			}
		}
	}()
	return a, nil
}

func (a *confirmationAdapter) refresh() {
	if a.stopped {
		return
	}
	presentation, active := a.presenter.Current()
	if !active {
		a.presenter.SetVisible(a.visible && a.allowed)
	}
	if presentation.ID != a.currentID {
		a.currentID = presentation.ID
		a.opening = a.opening[:0]
		for key := range a.held {
			a.opening = append(a.opening, key)
		}
	}
	snapshot := confirmationSnapshot{
		Active: active, ID: presentation.ID, Kind: presentation.Kind,
		Title: presentation.Title, Message: presentation.Message, Information: presentation.Information,
		Icon: presentation.Icon, CancelLabel: presentation.CancelLabel, ConfirmLabel: presentation.ConfirmLabel,
		InitialAction: presentation.InitialAction, OpeningKeys: a.opening,
	}
	encoded, _ := json.Marshal(snapshot)
	if string(encoded) == a.encoded {
		return
	}
	a.encoded = string(encoded)
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	// MIQT installs a finalizer; explicit Delete requires clearing that existing finalizer.
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *confirmationAdapter) stopPresentation() {
	a.once.Do(func() {
		a.stopped = true
		a.app.RemoveEventFilter(a.filter)
		a.presenter.Close()
		close(a.stop)
		// The worker can always stop without waiting for queued GUI callbacks.
		<-a.done
	})
}
