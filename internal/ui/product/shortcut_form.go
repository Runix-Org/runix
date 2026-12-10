package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"runix/internal/confirmation"
	"runix/internal/desktop"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/shortcutform"
	"runix/internal/shortcuts"
	"runix/internal/ui/searchview"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type shortcutFormAdapter struct {
	model               *qt.QAbstractListModel
	state               *shortcutform.State
	provider            *shortcuts.Provider
	browsers            *desktop.Browsers
	defaultID           func() string
	defaultReady        func() bool
	publisher           notifications.Publisher
	results             *searchview.Adapter
	catalog             func() *launchable.Catalog
	ctx                 context.Context
	cancel              context.CancelFunc
	previewCancel       context.CancelFunc
	previewKey          browserPreviewKey
	previewInstance     uint64
	previewReady        bool
	previewPending      bool
	previewSupported    bool
	previewHint         string
	previewDefaultName  string
	previewBrowserHint  string
	workers             sync.WaitGroup
	stopped             bool
	editingPaused       func() bool
	confirmation        *confirmation.Service
	leaveCancel         context.CancelFunc
	leaveID             uint64
	navigation          string
	navigationSequence  uint64
	confirmationChanged func()
	deleteCancel        context.CancelFunc
	groups              []shortcutform.Choice
	groupsReady         bool
}

// Browser capabilities depend on routing inputs, not the draft's name or description.
type browserPreviewKey struct {
	url, browserID, defaultID string
	generation                uint64
	defaultReady              bool
}

type shortcutFormCommand struct {
	Action   string `json:"action"`
	Instance uint64 `json:"instance"`
	Revision uint64 `json:"revision"`
	shortcutform.Draft
	TargetID   string `json:"target_id"`
	Generation uint64 `json:"generation"`
	Navigation string `json:"navigation"`
}

func installShortcutForm(engine *qml.QQmlApplicationEngine, provider *shortcuts.Provider,
	browsers *desktop.Browsers, defaultID func() string, defaultReady func() bool,
	results *searchview.Adapter, catalog func() *launchable.Catalog,
	publisher notifications.Publisher, confirmations *confirmation.Service,
) *shortcutFormAdapter {
	ctx, cancel := context.WithCancel(context.Background())
	a := &shortcutFormAdapter{
		state: shortcutform.New(), provider: provider, browsers: browsers,
		defaultID: defaultID, defaultReady: defaultReady, publisher: publisher,
		confirmation: confirmations, ctx: ctx, cancel: cancel, results: results, catalog: catalog,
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
		snapshot := a.formSnapshot()
		encoded, _ := json.Marshal(snapshot)
		return qt.NewQVariant14(string(encoded))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command shortcutFormCommand
		if err := json.Unmarshal([]byte(value.ToString()), &command); err != nil {
			return false
		}
		a.command(command)
		return true
	})
	engine.RootContext().SetContextProperty("shortcutFormState", a.model.QObject)
	a.watchGroups()
	return a
}

func (a *shortcutFormAdapter) watchGroups() {
	updates, unsubscribe := a.provider.SubscribeGroupCommands()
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
				type orderedChoice struct {
					shortcutform.Choice
					key string
				}
				ordered := make([]orderedChoice, 0, len(update.Groups))
				fold := cases.Fold()
				for _, group := range update.Groups {
					ordered = append(ordered, orderedChoice{
						Choice: shortcutform.Choice{ID: group.ID, Label: group.Name},
						key:    norm.NFC.String(fold.String(norm.NFC.String(group.Name))),
					})
				}
				slices.SortFunc(ordered, func(left, right orderedChoice) int {
					if left.ID == right.ID {
						return 0
					}
					if left.ID == shortcuts.GeneralGroupID {
						return -1
					}
					if right.ID == shortcuts.GeneralGroupID {
						return 1
					}
					if order := strings.Compare(left.key, right.key); order != 0 {
						return order
					}
					return strings.Compare(left.ID, right.ID)
				})
				choices := make([]shortcutform.Choice, len(ordered))
				for index, choice := range ordered {
					choices[index] = choice.Choice
				}
				mainthread.Start(func() {
					if a.stopped {
						return
					}
					a.groups, a.groupsReady = choices, true
					a.refresh()
				})
			}
		}
	}()
}

func (a *shortcutFormAdapter) refresh() {
	if a.stopped {
		return
	}
	snapshot := a.state.Snapshot()
	if snapshot.Active {
		a.state.SetCapabilities(a.capabilities(snapshot.BrowserID, snapshot.URL, snapshot.Private))
		a.schedulePreview(snapshot)
	}
	a.publish()
}

func (a *shortcutFormAdapter) captureSelected(id string, generation uint64) (shortcuts.Shortcut, error) {
	displayed, ok := a.results.CaptureTarget(id, generation)
	if !ok {
		return shortcuts.Shortcut{}, errors.New("shortcut selection is stale")
	}
	_, target, ok := a.catalog().Lookup(id)
	if !ok || target.Identity.ProviderID != a.provider.ID() || target.Generation != displayed.CatalogGeneration {
		return shortcuts.Shortcut{}, errors.New("shortcut selection changed; select it again")
	}
	return a.provider.Capture(target.Identity.ItemID, target.Generation)
}

func (a *shortcutFormAdapter) recapture(id string) (shortcuts.Shortcut, error) {
	_, target, ok := a.catalog().Lookup(id)
	if !ok || target.Identity.ProviderID != a.provider.ID() {
		return shortcuts.Shortcut{}, errors.New("shortcut changed or was deleted")
	}
	return a.provider.Capture(target.Identity.ItemID, target.Generation)
}

func (a *shortcutFormAdapter) command(command shortcutFormCommand) {
	if a.editingPaused != nil && a.editingPaused() && command.Action != "leave" {
		return
	}
	capabilities := a.capabilities(command.BrowserID, command.URL, command.Private)
	switch command.Action {
	case "open":
		groupID := command.GroupID
		if groupID == "" {
			groupID = shortcuts.GeneralGroupID
		}
		if a.state.OpenGroup(groupID, capabilities) {
			a.cancelLeave()
		}
	case "open-edit", "open-delete":
		item, err := a.captureSelected(command.TargetID, command.Generation)
		if err != nil {
			a.publisher.Create(notifications.Message{
				Source: "shortcut", Group: "open", Severity: notifications.Error,
				Title: "Could not open shortcut", SessionDetails: err.Error(),
			})
			return
		}
		a.cancelLeave()
		if command.Action == "open-edit" {
			a.state.OpenEdit(item, a.capabilities(item.BrowserID, item.URL, item.Private))
		} else if a.state.OpenDelete(item) {
			a.requestDelete(command)
		}
	case "edit":
		if a.state.Edit(command.Instance, command.Revision, command.Draft, capabilities) {
			a.cancelLeave()
		}
	case "leave":
		a.leave(command.Instance, command.Revision, command.Navigation)
	case "submit":
		draft, ok := a.state.BeginSubmit(command.Instance, command.Revision, capabilities)
		if ok {
			a.cancelLeave()
			a.submit(command.Instance, command.Revision, draft)
		}
	default:
		return
	}
	snapshot := a.state.Snapshot()
	if snapshot.Active && (command.Action == "open" || command.Action == "open-edit" || command.Action == "edit") {
		a.schedulePreview(snapshot)
	}
	a.publish()
}

func (a *shortcutFormAdapter) leave(instance, revision uint64, navigation string) {
	if navigation != "back" && navigation != "notifications-history" && navigation != "general" &&
		navigation != "appearance" && navigation != "shortcut" &&
		navigation != "network" && navigation != "calculator" {
		return
	}
	snapshot := a.state.Snapshot()
	if !snapshot.Active || snapshot.Instance != instance || snapshot.Revision != revision ||
		snapshot.Busy || a.leaveCancel != nil {
		return
	}
	if !snapshot.Dirty {
		a.state.Discard(instance, revision)
		a.navigationSequence++
		a.navigation = navigation
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	ticket, err := a.confirmation.Submit(ctx, confirmation.Request{
		Kind: confirmation.Warning, Title: "Discard unsaved changes?",
		Message:      "Your shortcut changes will not be saved.",
		ConfirmLabel: "Discard changes", CancelLabel: "Cancel",
		Icon: confirmation.WarningIcon, Source: fmt.Sprintf("shortcut-form:%d", instance),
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
			if outcome == confirmation.Confirmed && a.state.Discard(instance, revision) {
				a.navigation = navigation
				a.navigationSequence++
			}
			a.publish()
		})
	}()
}

func (a *shortcutFormAdapter) cancelLeave() {
	if a.leaveCancel != nil {
		a.leaveCancel()
		a.leaveCancel = nil
		a.leaveID++
		if a.confirmationChanged != nil {
			a.confirmationChanged()
		}
	}
}

func (a *shortcutFormAdapter) requestDelete(command shortcutFormCommand) {
	instance := a.state.Snapshot().Deletion.Instance
	item, ok := a.state.DeleteTarget(instance)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	ticket, err := a.confirmation.Submit(ctx, confirmation.Request{
		Kind: confirmation.Destructive, Title: "Delete shortcut?",
		Message: item.Name, Information: "This shortcut will be deleted. You cannot undo this.",
		ConfirmLabel: "Delete", CancelLabel: "Cancel", Icon: confirmation.WarningIcon,
		Source: fmt.Sprintf("shortcut-delete:%d", instance),
	})
	if err != nil {
		cancel()
		a.state.CancelDelete(instance)
		return
	}
	a.deleteCancel = cancel
	if a.confirmationChanged != nil {
		a.confirmationChanged()
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		outcome := <-ticket.Result
		mainthread.Start(func() {
			if a.stopped {
				return
			}
			target, current := a.state.DeleteTarget(instance)
			if !current {
				return
			}
			a.deleteCancel = nil
			cancel()
			if outcome != confirmation.Confirmed {
				a.state.CancelDelete(instance)
				a.publish()
				return
			}
			// The decision owns its record, not a search projection that hide may reset.
			latest, captureErr := a.recapture(command.TargetID)
			if captureErr != nil || latest.ID != target.ID || latest.Revision != target.Revision {
				a.state.CancelDelete(instance)
				a.publisher.Create(notifications.Message{
					Source: "shortcut", Group: "delete", Severity: notifications.Error,
					Title:   "Could not delete shortcut",
					Message: "This shortcut changed or was deleted. Open Actions again.",
				})
			} else if captured, begin := a.state.BeginDelete(instance); begin {
				a.delete(instance, captured)
			}
			a.publish()
		})
	}()
}

type shortcutFormSnapshot struct {
	shortcutform.Snapshot
	Navigation         string `json:"navigation"`
	NavigationSequence uint64 `json:"navigation_sequence"`
}

func (a *shortcutFormAdapter) formSnapshot() shortcutFormSnapshot {
	return shortcutFormSnapshot{
		Snapshot: a.state.Snapshot(), Navigation: a.navigation,
		NavigationSequence: a.navigationSequence,
	}
}

func (a *shortcutFormAdapter) submit(instance, revision uint64, draft shortcutform.Draft) {
	item, editing := a.state.EditTarget()
	item.Name, item.URL, item.Description = draft.Name, draft.URL, draft.Description
	item.BrowserID, item.Private, item.GroupID = draft.BrowserID, draft.Private, draft.GroupID
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		var err error
		if editing {
			_, err = a.provider.Update(a.ctx, item)
		} else {
			_, err = a.provider.Create(a.ctx, item)
		}
		mainthread.Start(func() {
			if a.stopped || !a.state.Complete(instance, revision, err, errors.Is(err, shortcuts.ErrDuplicateName)) {
				return
			}
			summary, failure, key := "Shortcut created", "Could not create shortcut", "create"
			if editing {
				summary, failure, key = "Shortcut updated", "Could not update shortcut", "update"
			}
			if err == nil {
				a.publisher.Create(notifications.Message{
					Source: "shortcut", Group: key, Severity: notifications.Success, Title: summary,
				})
			} else if !errors.Is(err, shortcuts.ErrDuplicateName) {
				a.publisher.Create(notifications.Message{
					Source: "shortcut", Group: key, Severity: notifications.Error,
					Title: failure, SessionDetails: err.Error(),
				})
			}
			a.publish()
		})
	}()
}

func (a *shortcutFormAdapter) delete(instance uint64, item shortcuts.Shortcut) {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := a.provider.Delete(a.ctx, item.ID, item.Revision)
		mainthread.Start(func() {
			if a.stopped || !a.state.CompleteDelete(instance, err) {
				return
			}
			if err == nil {
				a.publisher.Create(notifications.Message{
					Source: "shortcut", Group: "delete", Severity: notifications.Success,
					Title: "Shortcut deleted",
				})
			} else {
				message := "Could not delete the shortcut. Try Delete again."
				if errors.Is(err, shortcuts.ErrConflict) {
					message = "This shortcut changed or was deleted. Open Actions again."
				}
				a.publisher.Create(notifications.Message{
					Source: "shortcut", Group: "delete", Severity: notifications.Error,
					Title: "Could not delete shortcut", Message: message, SessionDetails: err.Error(),
				})
			}
			a.publish()
		})
	}()
}

func (a *shortcutFormAdapter) capabilities(browserID, rawURL string, _ bool) shortcutform.Capabilities {
	snapshot := a.browsers.Snapshot()
	key := a.browserPreviewContext(browserID, rawURL, snapshot.Generation)
	choices := make([]shortcutform.Choice, 1, len(snapshot.Choices)+2)
	choices[0] = shortcutform.Choice{Label: "Default browser — checking…"}
	if !key.defaultReady {
		choices[0].Label = "Default browser — unavailable"
		choices[0].Unavailable = true
	}
	found := browserID == ""
	for _, browser := range snapshot.Choices {
		choices = append(choices, shortcutform.Choice{ID: browser.ID, Label: browser.Name})
		found = found || browser.ID == browserID
	}
	if !found {
		choices = append(choices, shortcutform.Choice{
			ID: browserID, Label: "Unavailable — " + browserID, Unavailable: true,
		})
	}
	hint := "Checking browser support…"
	if !key.defaultReady && browserID == "" {
		hint = "The default browser preference is unavailable. Choose an available browser."
	}
	if a.previewReady && a.previewKey == key {
		if key.defaultReady {
			choices[0].Unavailable = a.previewDefaultName == ""
			choices[0].Label = "Default browser — unavailable"
			if a.previewDefaultName != "" {
				choices[0].Label = "Default browser — " + a.previewDefaultName
			}
		}
		return shortcutform.Capabilities{
			Choices: choices, PrivateSupported: a.previewSupported, PrivateHint: a.previewHint,
			BrowserHint: a.previewBrowserHint, Groups: a.groups, GroupsReady: a.groupsReady,
			GroupsHint: "Shortcut groups are not available. Wait for loading or reopen runix after a storage error.",
		}
	}
	return shortcutform.Capabilities{
		Choices: choices, PrivateHint: hint, Groups: a.groups, GroupsReady: a.groupsReady,
		GroupsHint: "Shortcut groups are not available. Wait for loading or reopen runix after a storage error.",
	}
}

func (a *shortcutFormAdapter) schedulePreview(draft shortcutform.Snapshot) {
	if !draft.Active || a.stopped {
		return
	}
	browsers := a.browsers.Snapshot()
	key := a.browserPreviewContext(draft.BrowserID, draft.URL, browsers.Generation)
	if a.previewInstance == draft.Instance && a.previewKey == key && (a.previewReady || a.previewPending) {
		return
	}
	if a.previewCancel != nil {
		a.previewCancel()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.previewCancel = cancel
	a.previewKey, a.previewInstance = key, draft.Instance
	a.previewReady, a.previewPending = false, true
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		timer := time.NewTimer(150 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		request := desktop.URLRequest{
			URL: key.url, DefaultBrowserID: key.defaultID, Generation: key.generation,
		}
		var inherited desktop.URLResult
		var inheritErr error
		if key.defaultReady {
			inherited, inheritErr = a.browsers.Preview(ctx, request)
		}
		selected, selectedErr := inherited, inheritErr
		if key.browserID != "" {
			request.BrowserID = key.browserID
			selected, selectedErr = a.browsers.Preview(ctx, request)
		}
		var effective desktop.Browser
		defaultName := ""
		for _, browser := range browsers.Choices {
			if browser.ID == selected.BrowserID {
				effective = browser
			}
			if key.defaultReady && inheritErr == nil && browser.ID == inherited.BrowserID {
				defaultName = browser.Name
			}
		}
		mainthread.Start(func() {
			if a.stopped || ctx.Err() != nil {
				return
			}
			current := a.state.Snapshot()
			live := a.browserPreviewContext(current.BrowserID, current.URL, a.browsers.Snapshot().Generation)
			if !current.Active || current.Instance != draft.Instance || live != key || a.previewKey != key {
				return
			}
			a.previewReady, a.previewPending = true, false
			a.previewDefaultName = defaultName
			a.previewBrowserHint = ""
			pinnedAvailable := key.browserID == ""
			for _, browser := range browsers.Choices {
				pinnedAvailable = pinnedAvailable || browser.ID == key.browserID
			}
			if !pinnedAvailable {
				a.previewBrowserHint = "The saved browser is unavailable. No fallback browser is available."
				if selectedErr == nil && effective.ID != "" {
					a.previewBrowserHint = "The saved browser is unavailable. Runix will use " + effective.Name + "."
				}
			}
			a.previewSupported = selectedErr == nil && effective.ID != "" && effective.Private
			a.previewHint = "This browser has no supported Private action. Choose another browser or turn off Private."
			if a.previewSupported {
				a.previewHint = ""
			} else if selectedErr != nil || effective.ID == "" {
				a.previewHint = "No available browser supports this URL. Choose another browser or turn off Private."
			}
			a.state.SetCapabilities(a.capabilities(current.BrowserID, current.URL, current.Private))
			a.publish()
		})
	}()
}

func (a *shortcutFormAdapter) browserPreviewContext(browserID, rawURL string, generation uint64) browserPreviewKey {
	key := browserPreviewKey{
		url: "https://runix.invalid/", browserID: browserID, generation: generation,
		defaultReady: a.defaultReady == nil || a.defaultReady(),
	}
	// Before a valid URL is entered, HTTPS gives the default choice a useful preview.
	if scheme, _, _ := strings.Cut(strings.TrimSpace(rawURL), ":"); strings.EqualFold(scheme, "http") {
		key.url = "http://runix.invalid/"
	}
	if a.defaultID != nil && key.defaultReady {
		key.defaultID = a.defaultID()
	}
	return key
}

func (a *shortcutFormAdapter) publish() {
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *shortcutFormAdapter) stop() {
	a.stopped = true
	a.cancelLeave()
	if a.deleteCancel != nil {
		a.deleteCancel()
	}
	if a.previewCancel != nil {
		a.previewCancel()
	}
	a.cancel()
	a.workers.Wait()
}
