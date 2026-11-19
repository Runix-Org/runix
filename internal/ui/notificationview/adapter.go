// Package notificationview delivers bounded in-window notifications on the GUI thread.
package notificationview

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"runtime"
	"sync"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/notifications"
)

//go:embed Notifications.qml
var document []byte

// Adapter owns the delivery worker; Stop must precede engine destruction.
type Adapter struct {
	service  *notifications.Service
	model    *qt.QAbstractListModel
	timer    *qt.QTimer
	done     chan struct{}
	stop     chan struct{}
	once     sync.Once
	stopped  bool
	encoded  string
	progress float64
	last     time.Time
}

// Install exposes a model and an embedded component without creating another window.
func Install(engine *qml.QQmlApplicationEngine, service *notifications.Service) (*Adapter, error) {
	a := &Adapter{
		service: service, model: qt.NewQAbstractListModel2(engine.QObject),
		done: make(chan struct{}), stop: make(chan struct{}), last: time.Now(),
	}
	const snapshotRole = int(qt.UserRole) + 1
	const progressRole = snapshotRole + 1
	const commandRole = progressRole + 1
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{
			snapshotRole: []byte("snapshot"), progressRole: []byte("progress"), commandRole: []byte("command"),
		}
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 {
			return qt.NewQVariant()
		}
		switch role {
		case snapshotRole:
			return qt.NewQVariant14(a.encoded)
		case progressRole:
			return qt.NewQVariant9(a.progress)
		default:
			return qt.NewQVariant()
		}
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
			Op    string `json:"op"`
			ID    uint64 `json:"id"`
			Value bool   `json:"value"`
		}
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		a.advance()
		switch command.Op {
		case "visible":
			service.SetVisible(command.Value)
		case "reading":
			service.SetReading(command.ID, command.Value)
		case "presented":
			service.SetPresented(command.ID)
		case "read":
			service.MarkRead(command.ID)
		case "dismiss":
			service.Dismiss(command.ID)
		case "copy":
			entry, ok := service.Get(command.ID)
			if !ok {
				return false
			}
			text := entry.Title
			for _, part := range []string{entry.Message, entry.Details, entry.SessionDetails} {
				if part != "" {
					text += "\n\n" + part
				}
			}
			if entry.Count > 1 {
				text += fmt.Sprintf("\n\nRepeated %d times.", entry.Count)
			}
			qt.QGuiApplication_Clipboard().SetText(text)
		default:
			return false
		}
		return true
	})
	a.refresh()
	engine.RootContext().SetContextProperty("notificationState", a.model.QObject)
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/notificationview/Notifications.qml")
	defer url.Delete()
	component.SetData(document, url)
	if !component.IsReady() {
		return nil, fmt.Errorf("load notifications: %s", component.ErrorString())
	}
	engine.RootContext().SetContextProperty("runixNotificationsComponent", component.QObject)
	a.timer = qt.NewQTimer2(engine.QObject)
	a.timer.OnTimeout(func() {
		if !a.stopped {
			a.advance()
		}
	})
	a.timer.Start(250)
	go func() {
		defer close(a.done)
		for {
			select {
			case <-a.stop:
				return
			case _, ok := <-service.Changes():
				if !ok {
					return
				}
				// One queued delivery at a time, including during large publication bursts.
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

func (a *Adapter) advance() {
	now := time.Now()
	a.service.Advance(now.Sub(a.last))
	a.last = now
}

func (a *Adapter) refresh() {
	a.advance()
	entries, queued := a.service.Presentation()
	progress := -1.0
	for i := range entries {
		if entries[i].ID == 0 {
			continue
		}
		if entries[i].Progress != nil {
			progress = *entries[i].Progress
		}
		entries[i].Progress = nil
		entries[i].UpdatedAt = time.Time{}
	}
	data, _ := json.Marshal(struct {
		Entries       []notifications.Entry `json:"entries"`
		Queued        int                   `json:"queued"`
		ReducedMotion bool                  `json:"reduced_motion"`
	}{entries, queued, a.service.ReducedMotion()})
	encoded := string(data)
	roles := make([]int, 0, 2)
	const snapshotRole = int(qt.UserRole) + 1
	const progressRole = snapshotRole + 1
	if encoded != a.encoded {
		a.encoded = encoded
		roles = append(roles, snapshotRole)
	}
	if progress != a.progress {
		a.progress = progress
		roles = append(roles, progressRole)
	}
	if len(roles) == 0 {
		return
	}
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged2(index, index, roles)
}

// Stop rejects late Qt delivery and joins the worker before engine teardown.
func (a *Adapter) Stop() {
	a.once.Do(func() {
		a.stopped = true
		a.timer.Stop()
		close(a.stop)
		<-a.done
	})
}
