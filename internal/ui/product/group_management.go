package product

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"runix/internal/confirmation"
	"runix/internal/search"
	"runix/internal/shortcutgroupform"
	"runix/internal/shortcuts"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type groupFormAdapter struct {
	model               *qt.QAbstractListModel
	state               *shortcutgroupform.State
	icons               []groupIconInfo
	provider            *shortcuts.Provider
	ctx                 context.Context
	cancel              context.CancelFunc
	workers             sync.WaitGroup
	stopped             bool
	editingPaused       func() bool
	confirmation        *confirmation.Service
	leaveCancel         context.CancelFunc
	leaveID             uint64
	confirmationChanged func()
	management          *groupManagementAdapter
}

type groupRow struct {
	ID          string `json:"id"`
	Revision    int64  `json:"revision"`
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	IconSource  string `json:"icon_source"`
	MemberCount int    `json:"member_count"`
}

type groupIconInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Icon      string `json:"icon"`
	Available bool   `json:"available"`
}

type groupFormSnapshot struct {
	shortcutgroupform.Snapshot
	Icons            []groupIconInfo `json:"icons"`
	PickerGeneration string          `json:"picker_generation"`
}

func (a *groupFormAdapter) snapshot() groupFormSnapshot {
	return groupFormSnapshot{
		Snapshot: a.state.Snapshot(), Icons: a.icons, PickerGeneration: "shortcut-group-icons-v1",
	}
}

type groupCollectionSnapshot struct {
	Status     string                `json:"status"`
	Error      string                `json:"error"`
	Generation uint64                `json:"generation"`
	Rows       []groupRow            `json:"rows"`
	Query      string                `json:"query"`
	Matches    []string              `json:"matches"`
	Deletion   groupDeletionSnapshot `json:"deletion"`
}

type groupManagementAdapter struct {
	model             *qt.QAbstractListModel
	provider          *shortcuts.Provider
	snapshot          groupCollectionSnapshot
	stopped           bool
	ctx               context.Context
	cancel            context.CancelFunc
	workers           sync.WaitGroup
	publishGeneration atomic.Uint64
	deletion          *groupDeletionAdapter
	index             *search.Index
}

type groupCollectionCommand struct {
	Action         string `json:"action"`
	Query          string `json:"query"`
	GroupID        string `json:"group_id"`
	GroupRevision  int64  `json:"group_revision"`
	SourceInstance string `json:"source_instance"`
}

func installGroupManagement(engine *qml.QQmlApplicationEngine, provider *shortcuts.Provider) *groupManagementAdapter {
	ctx, cancel := context.WithCancel(context.Background())
	a := &groupManagementAdapter{
		provider: provider, ctx: ctx, cancel: cancel,
		snapshot: groupCollectionSnapshot{Status: "loading", Rows: []groupRow{}},
	}
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	a.model = qt.NewQAbstractListModel2(engine.QObject)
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
		encoded, _ := json.Marshal(a.snapshot)
		return qt.NewQVariant14(string(encoded))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool, index *qt.QModelIndex,
		value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command groupCollectionCommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		if command.Action == "refresh" {
			a.refreshCurrent()
		}
		if command.Action == "query" {
			a.snapshot.Query = command.Query
			a.publish()
		}
		if command.Action == "delete" && a.deletion != nil {
			a.deletion.request(command.GroupID, command.GroupRevision, command.SourceInstance)
		}
		return true
	})
	engine.RootContext().SetContextProperty("shortcutGroupsState", a.model.QObject)
	a.watchGroups()
	return a
}

func (a *groupManagementAdapter) refreshCurrent() {
	snapshot, err := a.provider.CaptureSnapshot()
	if err != nil {
		a.publishGeneration.Add(1)
		if a.snapshot.Generation == 0 {
			a.snapshot.Status = "loading"
		} else {
			a.snapshot.Status = "error"
			a.snapshot.Error = "Shortcut groups could not be loaded. Restart runix to retry."
		}
		a.snapshot.Generation++
		a.publish()
		return
	}
	a.refresh(snapshot)
}

func (a *groupManagementAdapter) watchGroups() {
	updates, unsubscribe := a.provider.SubscribeSnapshots()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer unsubscribe()
		for {
			select {
			case <-a.ctx.Done():
				return
			case update, ok := <-updates:
				if !ok {
					return
				}
				if !update.Ready {
					generation := a.publishGeneration.Add(1)
					mainthread.Start(func() {
						if a.stopped || a.publishGeneration.Load() != generation {
							return
						}
						a.snapshot.Generation++
						if update.Err != nil {
							a.snapshot.Status = "error"
							a.snapshot.Error = "Shortcut groups could not be loaded. Restart runix to retry."
						} else {
							a.snapshot.Status = "loading"
							a.snapshot.Error = ""
						}
						a.publish()
					})
					continue
				}
				a.refresh(update.Snapshot)
			}
		}
	}()
}

func (a *groupManagementAdapter) refresh(snapshot shortcuts.Snapshot) {
	generation := a.publishGeneration.Add(1)
	counts := make(map[string]int, len(snapshot.Groups))
	for _, item := range snapshot.Shortcuts {
		counts[item.GroupID]++
	}
	type sortedRow struct {
		row groupRow
		key string
	}
	rows := make([]sortedRow, 0, len(snapshot.Groups))
	fold := cases.Fold()
	icons := shortcuts.GroupIcons()
	for _, group := range snapshot.Groups {
		iconSource := ""
		if slices.Contains(icons, group.Icon) {
			iconSource = "runix-icon:" + group.Icon
		}
		rows = append(rows, sortedRow{
			row: groupRow{
				ID: group.ID, Revision: group.Revision, Name: group.Name,
				Icon: group.Icon, IconSource: iconSource, MemberCount: counts[group.ID],
			},
			key: norm.NFC.String(fold.String(norm.NFC.String(group.Name))),
		})
	}
	slices.SortFunc(rows, func(left, right sortedRow) int {
		if left.row.ID == right.row.ID {
			return 0
		}
		if left.row.ID == shortcuts.GeneralGroupID {
			return -1
		}
		if right.row.ID == shortcuts.GeneralGroupID {
			return 1
		}
		if compared := strings.Compare(left.key, right.key); compared != 0 {
			return compared
		}
		return strings.Compare(left.row.ID, right.row.ID)
	})
	ordered := make([]groupRow, len(rows))
	for i := range rows {
		ordered[i] = rows[i].row
	}
	mainthread.Start(func() {
		if a.stopped || a.publishGeneration.Load() != generation {
			return
		}
		query := a.snapshot.Query
		records := make([]search.Record, len(ordered))
		for i, row := range ordered {
			records[i] = search.Record{ID: row.ID, Title: row.Name, Fields: []search.Field{
				{Kind: search.FieldName, Value: row.Name},
			}}
		}
		policy := search.DefaultPolicy()
		policy.ResultLimit = max(1, len(records))
		a.index = search.NewIndex(records, policy)
		a.snapshot = groupCollectionSnapshot{
			Status: "ready", Generation: a.snapshot.Generation + 1, Rows: ordered, Query: query,
		}
		a.publish()
	})
}

func (a *groupManagementAdapter) publish() {
	if a.stopped {
		return
	}
	a.snapshot.Matches = []string{}
	if a.index != nil {
		for _, record := range a.index.Search(a.ctx, a.snapshot.Query) {
			a.snapshot.Matches = append(a.snapshot.Matches, record.ID)
		}
	}
	if a.deletion != nil {
		a.snapshot.Deletion = a.deletion.snapshot
	}
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *groupManagementAdapter) stop() {
	if a.stopped {
		return
	}
	a.stopped = true
	if a.deletion != nil && a.deletion.cancel != nil {
		a.deletion.cancel()
	}
	a.cancel()
	a.workers.Wait()
}

type groupFormCommand struct {
	Action        string                  `json:"action"`
	Instance      uint64                  `json:"instance"`
	Revision      uint64                  `json:"revision"`
	Draft         shortcutgroupform.Draft `json:"draft"`
	GroupID       string                  `json:"group_id"`
	GroupRevision int64                   `json:"group_revision"`
}

func installGroupForm(
	engine *qml.QQmlApplicationEngine, provider *shortcuts.Provider, confirmation *confirmation.Service,
) *groupFormAdapter {
	ctx, cancel := context.WithCancel(context.Background())
	a := &groupFormAdapter{
		state: shortcutgroupform.New(), provider: provider, ctx: ctx, cancel: cancel, confirmation: confirmation,
	}
	iconIDs := shortcuts.GroupIcons()
	a.icons = make([]groupIconInfo, len(iconIDs))
	for index, icon := range iconIDs {
		// The bounded Lucide catalog contains nonempty ASCII identifiers.
		label := strings.ReplaceAll(icon, "-", " ")
		label = strings.ToUpper(label[:1]) + label[1:]
		a.icons[index] = groupIconInfo{ID: icon, Name: label, Icon: icon, Available: true}
	}
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	a.model = qt.NewQAbstractListModel2(engine.QObject)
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
		encoded, _ := json.Marshal(a.snapshot())
		return qt.NewQVariant14(string(encoded))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool, index *qt.QModelIndex,
		value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command groupFormCommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		a.command(command)
		return true
	})
	engine.RootContext().SetContextProperty("shortcutGroupFormState", a.model.QObject)
	return a
}

func (a *groupFormAdapter) command(command groupFormCommand) {
	if a.stopped {
		return
	}
	switch command.Action {
	case "open":
		if a.editingPaused != nil && a.editingPaused() {
			return
		}
		a.state.Open()
	case "open-edit":
		if a.editingPaused != nil && a.editingPaused() {
			return
		}
		group, err := a.provider.CaptureGroup(command.GroupID)
		if err != nil {
			if a.management != nil {
				a.management.refreshCurrent()
			}
			return
		}
		if group.Group.Revision != command.GroupRevision {
			if a.management != nil {
				a.management.refreshCurrent()
			}
			return
		}
		a.state.OpenEdit(group.Group)
	case "edit":
		if a.editingPaused != nil && a.editingPaused() {
			return
		}
		a.cancelLeave()
		a.state.Edit(command.Instance, command.Revision, command.Draft)
	case "discard":
		a.state.Discard(command.Instance, command.Revision)
	case "leave":
		a.leave(command.Instance, command.Revision)
	case "submit":
		if a.editingPaused != nil && a.editingPaused() {
			return
		}
		a.submit(command.Instance, command.Revision)
	}
	a.publish()
}

func (a *groupFormAdapter) leave(instance, revision uint64) {
	snapshot := a.state.Snapshot()
	if !snapshot.Active || snapshot.Instance != instance || snapshot.Revision != revision ||
		snapshot.Busy || a.leaveCancel != nil {
		return
	}
	if !snapshot.Dirty {
		a.state.Discard(instance, revision)
		a.publish()
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	ticket, err := a.confirmation.Submit(ctx, confirmation.Request{
		Kind: confirmation.Warning, Title: "Discard unsaved changes?",
		Message: "Your group changes will not be saved.", ConfirmLabel: "Discard changes",
		CancelLabel: "Cancel", Icon: confirmation.WarningIcon,
		Source: fmt.Sprintf("shortcut-group-form:%d", instance),
	})
	if err != nil {
		cancel()
		return
	}
	a.leaveCancel = cancel
	a.leaveID++
	leaveID := a.leaveID
	if a.confirmationChanged != nil {
		a.confirmationChanged()
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		outcome := <-ticket.Result
		mainthread.Start(func() {
			if a.stopped || a.leaveID != leaveID {
				return
			}
			a.leaveCancel = nil
			cancel()
			if outcome == confirmation.Confirmed {
				a.state.Discard(instance, revision)
			}
			a.publish()
			if a.confirmationChanged != nil {
				a.confirmationChanged()
			}
		})
	}()
}

func (a *groupFormAdapter) cancelLeave() {
	if a.leaveCancel != nil {
		a.leaveCancel()
		a.leaveCancel = nil
		a.leaveID++
		if a.confirmationChanged != nil {
			a.confirmationChanged()
		}
	}
}

func (a *groupFormAdapter) submit(instance, revision uint64) {
	group, ok := a.state.BeginSubmit(instance, revision)
	if !ok || a.stopped {
		return
	}
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		var err error
		if group.ID == "" {
			_, err = a.provider.CreateGroup(a.ctx, group)
		} else {
			_, err = a.provider.UpdateGroup(a.ctx, group)
		}
		mainthread.Start(func() {
			if a.stopped {
				return
			}
			a.state.Complete(instance, revision, err)
			a.publish()
		})
	}()
}

func (a *groupFormAdapter) publish() {
	if a.stopped {
		return
	}
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *groupFormAdapter) stop() {
	a.cancelLeave()
	a.stopped = true
	a.cancel()
	a.workers.Wait()
}
