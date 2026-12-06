// Package historyview adapts durable notification history to an in-window Qt model.
package historyview

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
	"runix/internal/ui/notificationview"
)

//go:embed History.qml
var document []byte

var nextOwner atomic.Uint64

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
)

type row struct {
	notifications.Entry
	Icon      string `json:"icon"`
	LocalTime string `json:"local_time"`
	Day       string `json:"day"`
	CountText string `json:"count_text"`
	Repeated  bool   `json:"repeated"`
}

type state struct {
	Entries     []row  `json:"entries"`
	Query       string `json:"query"`
	Filter      string `json:"filter"`
	TotalCount  int    `json:"total_count"`
	UnreadCount int    `json:"unread_count"`
	Loading     bool   `json:"loading"`
	Available   bool   `json:"available"`
	Warning     string `json:"warning,omitempty"`
	Busy        bool   `json:"busy"`
	Revision    uint64 `json:"revision"`
}

type command struct {
	Op       string `json:"op"`
	ID       uint64 `json:"id"`
	Revision uint64 `json:"revision"`
	Value    string `json:"value,omitempty"`
	Bool     bool   `json:"bool,omitempty"`
}

// Adapter owns GUI-thread models and bounded background history refreshes.
type Adapter struct {
	service           *notifications.Service
	format            formattinglocale.Formatter
	confirmations     *confirmation.Service
	model             *qt.QAbstractListModel
	state             state
	encoded           string
	timer             *qt.QTimer
	once              sync.Once
	workers           sync.WaitGroup
	stopped           bool
	interactionActive bool
	inputAllowed      bool
	warned            bool
	owner             uint64
	instance          uint64
	queryGeneration   uint64
	query             string
	filter            string
	cancel            context.CancelFunc
	workContext       context.Context
	workCancel        context.CancelFunc
	inFlight          atomic.Bool
}

// Install exposes historyState and runixHistoryComponent. Stop before engine destruction.
func Install(
	engine *qml.QQmlApplicationEngine, service *notifications.Service, confirmations *confirmation.Service,
	format formattinglocale.Formatter,
) (*Adapter, error) {
	workContext, workCancel := context.WithCancel(context.Background())
	a := &Adapter{
		service: service, confirmations: confirmations, model: qt.NewQAbstractListModel2(engine.QObject),
		format: format,
		state:  state{Loading: true, Filter: "All"}, inputAllowed: true, filter: "All", workContext: workContext,
		workCancel: workCancel, instance: nextOwner.Add(1),
	}
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent != nil && parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if index == nil || !index.IsValid() || index.Row() != 0 {
			return qt.NewQVariant()
		}
		if role == snapshotRole {
			return qt.NewQVariant14(a.encoded)
		}
		return qt.NewQVariant()
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || index == nil || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var request command
		if json.Unmarshal([]byte(value.ToString()), &request) != nil {
			return false
		}
		a.dispatch(request)
		return true
	})
	a.publishData(false)
	engine.RootContext().SetContextProperty("historyState", a.model.QObject)
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	component.SetParent(engine.QObject)
	url := qt.NewQUrl3("qrc:/runix/historyview/History.qml")
	runtime.SetFinalizer(url, nil)
	component.SetData(document, url)
	url.Delete()
	if !component.IsReady() {
		workCancel()
		return nil, fmt.Errorf("load notification history: %s", component.ErrorString())
	}
	engine.RootContext().SetContextProperty("runixHistoryComponent", component.QObject)
	a.timer = qt.NewQTimer2(engine.QObject)
	a.timer.OnTimeout(func() {
		if !a.stopped && a.interactionActive {
			a.refreshAsync()
		}
	})
	a.timer.Start(500)
	a.refreshAsync()
	return a, nil
}

func (a *Adapter) publish() { a.publishData(true) }

func (a *Adapter) publishData(advanceRevision bool) {
	if advanceRevision {
		a.state.Revision++
	}
	encoded, err := json.Marshal(a.state)
	if err == nil {
		a.encoded = string(encoded)
		parent := qt.NewQModelIndex()
		runtime.SetFinalizer(parent, nil)
		defer parent.Delete()
		index := a.model.Index(0, 0, parent)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		a.model.DataChanged(index, index)
	}
}

func (a *Adapter) refreshAsync() {
	if a.stopped || !a.inFlight.CompareAndSwap(false, true) {
		return
	}
	generation, query, filter := a.queryGeneration, a.query, a.filter
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		loadErr := a.service.WaitLoaded(a.workContext)
		if a.workContext.Err() != nil {
			a.inFlight.Store(false)
			return
		}
		severity := map[string]notifications.Severity{
			"Errors": notifications.Error, "Warnings": notifications.Warning,
			"Success": notifications.Success, "Info": notifications.Info,
		}[filter]
		entries := a.service.Query(notifications.Filter{Severity: severity, Search: query})
		all := a.service.Query(notifications.Filter{})
		unsaved := a.service.Unsaved()
		if a.workContext.Err() != nil {
			a.inFlight.Store(false)
			return
		}
		mainthread.Start(func() {
			a.inFlight.Store(false)
			if a.stopped {
				return
			}
			if generation != a.queryGeneration {
				a.refreshAsync()
				return
			}
			a.apply(entries, all, loadErr, unsaved)
		})
	}()
}

func project(entries []notifications.Entry, now time.Time, format formattinglocale.Formatter) []row {
	location := now
	today := location.Format("2006-01-02")
	yesterday := location.AddDate(0, 0, -1).Format("2006-01-02")
	rows := make([]row, 0, len(entries))
	completed := 0
	for i := range entries {
		e := entries[i]
		liveProgress := e.Severity == notifications.Progress && e.CompletedAt.IsZero()
		if !liveProgress {
			if completed >= 500 {
				continue
			}
			completed++
		}
		local := e.CreatedAt.In(now.Location())
		day := "Earlier"
		if local.Format("2006-01-02") == today {
			day = "Today"
		} else if local.Format("2006-01-02") == yesterday {
			day = "Yesterday"
		}
		icon := string(e.Severity)
		rows = append(rows, row{
			Entry: e, Icon: icon, LocalTime: format.CompactDateTime(local), Day: day,
			CountText: format.Unsigned(e.Count), Repeated: e.Count > 1,
		})
	}
	return rows
}

func sameActions(next, previous []row) bool {
	if len(next) != len(previous) {
		return false
	}
	for i := range next {
		current, prior := next[i], previous[i]
		if !sameActionEntry(current.Entry, prior.Entry) || current.Icon != prior.Icon ||
			current.LocalTime != prior.LocalTime || current.Day != prior.Day {
			return false
		}
	}
	return true
}

func sameActionEntry(current, prior notifications.Entry) bool {
	if current.Severity == notifications.Progress && current.CompletedAt.IsZero() &&
		prior.Severity == notifications.Progress && prior.CompletedAt.IsZero() {
		current.Progress, prior.Progress = nil, nil
		current.UpdatedAt, prior.UpdatedAt = time.Time{}, time.Time{}
	}
	return reflect.DeepEqual(current, prior)
}

func (a *Adapter) apply(entries, all []notifications.Entry, loadErr error, unsaved bool) {
	storageUnavailable := loadErr != nil || unsaved
	available := a.state.Available || loadErr == nil
	unread := 0
	for i := range all {
		if !all[i].Read {
			unread++
		}
	}
	rows := project(entries, time.Now(), a.format)
	if sameActions(rows, a.state.Entries) && len(all) == a.state.TotalCount && unread == a.state.UnreadCount &&
		!a.state.Loading && a.state.Available == available && (!storageUnavailable || a.warned) {
		a.state.Entries = rows
		return
	}
	actionChanged := !sameActions(rows, a.state.Entries) ||
		len(all) != a.state.TotalCount || unread != a.state.UnreadCount
	a.state.Entries, a.state.TotalCount, a.state.UnreadCount = rows, len(all), unread
	a.state.Query, a.state.Filter = a.query, a.filter
	a.state.Loading, a.state.Available = false, available
	if storageUnavailable && !a.warned {
		if a.state.Warning == "" {
			a.state.Warning = "Some notification history changes could not be saved. " +
				"Loaded notifications remain available."
			if !available {
				a.state.Warning = "Saved notification history is unavailable. Showing notifications from this session."
			}
		}
		a.warned = true
	}
	a.publishData(actionChanged)
}

func (a *Adapter) dispatch(c command) {
	if a.stopped {
		return
	}
	switch c.Op {
	case "active":
		a.setInteraction(c.Bool)
		return
	case "input":
		a.inputAllowed = c.Bool
		return
	case "query", "filter":
		if !a.interactionActive || a.state.Busy {
			return
		}
		if c.Op == "query" {
			a.query = c.Value
		} else {
			a.filter = c.Value
		}
		a.queryGeneration++
		a.state.Query, a.state.Filter = a.query, a.filter
		a.state.Loading = true
		a.publish()
		a.refreshAsync()
		return
	}
	if !a.interactionActive || !a.inputAllowed || a.state.Busy || a.state.Loading || c.Revision != a.state.Revision {
		return
	}
	switch c.Op {
	case "refresh":
		a.refreshAsync()
	case "read-all":
		if a.state.UnreadCount > 0 {
			a.service.MarkAllRead()
			a.refreshAsync()
		}
	case "read":
		if entry, ok := a.current(c); ok {
			a.service.MarkRead(entry.ID)
			a.refreshAsync()
		}
	case "delete":
		if entry, ok := a.current(c); ok {
			a.state.Busy = true
			a.publish()
			a.workers.Add(1)
			go a.delete(entry.ID)
		}
	case "clear":
		a.confirmClear()
	case "copy-message", "copy-details":
		if entry, ok := a.current(c); ok {
			a.copy(c.Op, entry)
		}
	}
}

func (a *Adapter) delete(id uint64) {
	defer a.workers.Done()
	err := a.service.DeleteHistory(context.Background(), id)
	if err != nil {
		a.service.Create(notifications.Message{
			Source: "notifications-history", Severity: notifications.Error,
			Title: "Could not delete notification", Message: "Notification history could not be changed. Try again.",
			Persistence: notifications.Session,
		})
	}
	mainthread.Start(func() {
		if a.stopped {
			return
		}
		a.state.Busy = false
		if err != nil {
			a.state.Warning = "This notification could not be deleted. Try again."
		}
		a.publish()
		a.refreshAsync()
	})
}

func (a *Adapter) current(c command) (notifications.Entry, bool) {
	if !a.interactionActive || !a.inputAllowed || a.state.Busy || c.Revision != a.state.Revision {
		return notifications.Entry{}, false
	}
	for _, displayed := range a.state.Entries {
		if displayed.ID != c.ID {
			continue
		}
		current, available, retained := a.service.Detail(c.ID)
		if !available || !retained || !sameActionEntry(displayed.Entry, current) {
			return notifications.Entry{}, false
		}
		return current, true
	}
	return notifications.Entry{}, false
}

func (a *Adapter) setInteraction(active bool) {
	if a.interactionActive == active {
		return
	}
	a.interactionActive = active
	if !active && a.cancel != nil {
		a.cancel()
		a.cancel = nil
		a.owner++
		a.state.Busy = false
		a.publish()
	}
	if active {
		a.refreshAsync()
	}
}

func (a *Adapter) confirmClear() {
	if a.stopped || !a.interactionActive || !a.inputAllowed ||
		a.confirmations == nil || a.cancel != nil || a.state.Busy {
		return
	}
	a.owner++
	owner := a.owner
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	ticket, err := a.confirmations.Submit(ctx, confirmation.Request{
		Kind: confirmation.Destructive, Title: "Clear Notifications History",
		Message:      "Remove all notifications from history? This action cannot be undone.",
		ConfirmLabel: "Clear History", CancelLabel: "Cancel",
		Icon: confirmation.DeleteIcon, Source: fmt.Sprintf("notifications-history-%d-%d", a.instance, owner),
		InitialAction: confirmation.CancelAction,
	})
	if err != nil {
		cancel()
		a.cancel = nil
		return
	}
	a.state.Busy = true
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		outcome, ok := <-ticket.Result
		mainthread.Start(func() {
			if owner != a.owner {
				return
			}
			if a.cancel != nil {
				a.cancel()
				a.cancel = nil
			}
			if a.stopped || !a.interactionActive {
				return
			}
			if !ok || outcome != confirmation.Confirmed {
				a.state.Busy = false
				a.publish()
				return
			}
			a.workers.Add(1)
			go func() {
				defer a.workers.Done()
				err := a.service.ClearHistory(context.Background())
				if err != nil {
					a.service.Create(notifications.Message{
						Source: "notifications-history", Severity: notifications.Error,
						Title:       "Could not clear notification history",
						Message:     "Notification history could not be changed. Confirm again to retry.",
						Persistence: notifications.Session,
					})
				}
				mainthread.Start(func() {
					if a.stopped {
						return
					}
					a.state.Busy = false
					if err != nil {
						a.state.Warning = "History could not be cleared. Confirm again to retry."
					} else if a.service.Unsaved() {
						a.state.Warning = "Some earlier notification history changes could not be saved."
					} else {
						a.state.Warning = ""
					}
					a.publish()
					a.refreshAsync()
				})
			}()
		})
	}()
}

func (a *Adapter) copy(op string, entry notifications.Entry) {
	text := notificationview.MessageText(entry)
	if op == "copy-details" {
		text = notificationview.DetailText(entry, a.format)
	}
	qt.QGuiApplication_Clipboard().SetText(text)
}

// Stop cancels route-owned confirmation and rejects all future Qt deliveries.
func (a *Adapter) Stop() {
	a.once.Do(func() {
		a.stopped = true
		a.setInteraction(false)
		a.workCancel()
	})
	a.workers.Wait()
}
