package qmlbridge

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
)

const (
	labConfirmationSnapshotRole = int(qt.UserRole) + 1 + iota
	labConfirmationCommandRole
)

type labConfirmationAdapter struct {
	state                     *qt.QAbstractListModel
	root                      *qt.QModelIndex
	app                       *qt.QApplication
	filter                    *qt.QObject
	service                   *confirmation.Service
	presenter                 *confirmation.Presenter
	visible, allowed, stopped bool
	currentID                 uint64
	held                      map[int]bool
	opening                   []int
	leavePending              bool
	leaveToken                uint64
	leaveConfirmed            bool
	cancel                    context.CancelFunc
	worker                    sync.WaitGroup
}

type labConfirmationSnapshot struct {
	Active         bool                `json:"active"`
	ID             uint64              `json:"id"`
	Kind           confirmation.Kind   `json:"kind"`
	Title          string              `json:"title"`
	Message        string              `json:"message"`
	Information    string              `json:"information"`
	Icon           confirmation.Icon   `json:"icon"`
	CancelLabel    string              `json:"cancel_label"`
	ConfirmLabel   string              `json:"confirm_label"`
	InitialAction  confirmation.Action `json:"initial_action"`
	OpeningKeys    []int               `json:"opening_keys"`
	LeaveToken     uint64              `json:"leave_token"`
	LeaveConfirmed bool                `json:"leave_confirmed"`
}

func installLabConfirmation(app *qt.QApplication, engine *qml.QQmlApplicationEngine) (*labConfirmationAdapter, error) {
	service := confirmation.New()
	presenter, err := service.Attach()
	if err != nil {
		service.Close()
		return nil, err
	}
	a := &labConfirmationAdapter{
		state: qt.NewQAbstractListModel(), root: qt.NewQModelIndex(), app: app,
		filter: qt.NewQObject(), service: service, presenter: presenter, held: make(map[int]bool),
	}
	a.state.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	a.state.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{
			labConfirmationSnapshotRole: []byte("snapshot"),
			labConfirmationCommandRole:  []byte("command"),
		}
	})
	a.state.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.state.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != labConfirmationSnapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(a.snapshot())
	})
	a.state.OnSetData(func(
		_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != labConfirmationCommandRole {
			return false
		}
		var c struct {
			Action  string `json:"action"`
			Visible bool   `json:"visible"`
			Allowed bool   `json:"allowed"`
			Token   uint64 `json:"token"`
			Source  string `json:"source"`
			Title   string `json:"title"`
			Message string `json:"message"`
			ID      uint64 `json:"id"`
			Outcome string `json:"outcome"`
		}
		if json.Unmarshal([]byte(value.ToString()), &c) != nil {
			return false
		}
		switch c.Action {
		case "availability":
			a.visible, a.allowed = c.Visible, c.Allowed
			if !a.visible && a.cancel != nil {
				a.cancel()
				a.cancel = nil
				a.leaveToken, a.leaveConfirmed, a.leavePending = 0, false, false
			}
			a.presenter.SetVisible(a.visible)
		case "leave":
			if !a.visible || !a.allowed || c.Token == 0 || c.Source == "" || a.cancel != nil {
				return false
			}
			ctx, cancel := context.WithCancel(context.Background())
			ticket, err := a.service.Submit(ctx, confirmation.Request{
				Kind: confirmation.Warning, Title: c.Title, Message: c.Message,
				ConfirmLabel: "Discard Changes", CancelLabel: "Keep editing",
				Icon: confirmation.WarningIcon, Source: c.Source,
			})
			if err != nil {
				cancel()
				return false
			}
			a.cancel, a.leaveToken, a.leaveConfirmed, a.leavePending = cancel, c.Token, false, true
			a.await(ticket, ctx, c.Token)
		case "cancel-leave":
			if a.cancel != nil {
				a.cancel()
				a.cancel = nil
			}
			if presentation, active := a.presenter.Current(); active {
				a.presenter.Resolve(presentation.ID, confirmation.Dismissed)
			}
			a.leaveToken, a.leaveConfirmed, a.leavePending = 0, false, false
		case "resolve":
			var outcome confirmation.Outcome
			switch c.Outcome {
			case "confirmed":
				outcome = confirmation.Confirmed
			case "cancelled":
				outcome = confirmation.Cancelled
			case "dismissed":
				outcome = confirmation.Dismissed
			default:
				return false
			}
			if !a.presenter.Resolve(c.ID, outcome) {
				return false
			}
		default:
			return false
		}
		a.publish()
		return true
	})
	// The closures above dispatch all Qt-facing model operations on this GUI thread.
	a.filter.OnEventFilter(func(super func(*qt.QObject, *qt.QEvent) bool, watched *qt.QObject, event *qt.QEvent) bool {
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
	a.publish()
	engine.RootContext().SetContextProperty("labConfirmationState", a.state.QObject)
	return a, nil
}

func (a *labConfirmationAdapter) snapshot() string {
	v := labConfirmationSnapshot{LeaveConfirmed: a.leaveConfirmed, OpeningKeys: a.opening}
	if !a.leavePending {
		v.LeaveToken = a.leaveToken
	}
	p, active := a.presenter.Current()
	v.Active = active
	if p.ID != a.currentID {
		a.currentID = p.ID
		a.opening = a.opening[:0]
		for key := range a.held {
			a.opening = append(a.opening, key)
		}
		v.OpeningKeys = a.opening
	}
	if active {
		v.ID, v.Kind, v.Title, v.Message = p.ID, p.Kind, p.Title, p.Message
		v.Information, v.Icon = p.Information, p.Icon
		v.CancelLabel, v.ConfirmLabel, v.InitialAction = p.CancelLabel, p.ConfirmLabel, p.InitialAction
	}
	encoded, _ := json.Marshal(v)
	return string(encoded)
}

func (a *labConfirmationAdapter) await(ticket confirmation.Ticket, ctx context.Context, token uint64) {
	a.worker.Add(1)
	go func() {
		defer a.worker.Done()
		outcome, ok := <-ticket.Result
		if !ok || ctx.Err() != nil {
			return
		}
		mainthread.Start(func() {
			if a.stopped || a.leaveToken != token {
				return
			}
			a.cancel = nil
			a.leaveConfirmed = outcome == confirmation.Confirmed
			a.leavePending = false
			a.publish()
		})
	}()
}

func (a *labConfirmationAdapter) publish() {
	if a.stopped {
		return
	}
	index := a.state.Index(0, 0, a.root)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.state.DataChanged(index, index)
}

func (a *labConfirmationAdapter) Stop() {
	if a.stopped {
		return
	}
	a.stopped = true
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.app.RemoveEventFilter(a.filter)
	a.presenter.Close()
	a.service.Close()
	a.worker.Wait()
}

func (a *labConfirmationAdapter) Delete() {
	a.Stop()
	runtime.SetFinalizer(a.root, nil)
	runtime.SetFinalizer(a.state, nil)
	a.root.Delete()
	a.state.Delete()
	a.filter.Delete()
}
