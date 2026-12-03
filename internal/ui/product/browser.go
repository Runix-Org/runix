package product

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/data/licenses"
	"runix/internal/browserpreference"
	"runix/internal/desktop"
	"runix/internal/notifications"
	"runix/internal/usage"
)

type browserChoice struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Unavailable bool   `json:"unavailable"`
}

type browserSettings struct {
	preference    *browserpreference.Preference
	browsers      *desktop.Browsers
	publisher     notifications.Publisher
	cancel        context.CancelFunc
	worker        sync.WaitGroup
	refresh       func()
	stopped       bool
	changed       func()
	ctx           context.Context
	sourcePending bool
}

func installBrowserSettings(engine *qml.QQmlApplicationEngine, browsers *desktop.Browsers,
	publisher notifications.Publisher,
) *browserSettings {
	ctx, cancel := context.WithCancel(context.Background())
	b := &browserSettings{browsers: browsers, publisher: publisher, cancel: cancel, ctx: ctx}
	var err error
	b.preference, err = browserpreference.Open(ctx, usage.Environment{
		StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME"),
	})
	state := struct {
		ID      string          `json:"id"`
		Choices []browserChoice `json:"choices"`
		Busy    bool            `json:"busy"`
		Ready   bool            `json:"ready"`
		Error   string          `json:"error"`
	}{Ready: err == nil}
	report := func(summary string, failure error) {
		state.Error = failure.Error()
		fmt.Fprintf(os.Stderr, "%s: %v\n", summary, failure)
		publisher.Create(notifications.Message{
			Source: "browser", Group: "default-selection", Severity: notifications.Error,
			Title: summary, SessionDetails: failure.Error(),
		})
	}
	if err != nil {
		report("Could not load the default browser", err)
	}
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	model := qt.NewQAbstractListModel2(engine.QObject)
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
		snapshot := state
		snapshot.Busy = state.Busy || b.sourcePending
		encoded, _ := json.Marshal(snapshot)
		return qt.NewQVariant14(string(encoded))
	})
	b.refresh = func() {
		if b.stopped {
			return
		}
		if b.preference != nil {
			state.ID = b.preference.ID()
		}
		state.Choices = []browserChoice{{Label: "System default"}}
		found := state.ID == ""
		for _, browser := range b.browsers.Snapshot().Choices {
			state.Choices = append(state.Choices, browserChoice{ID: browser.ID, Label: browser.Name})
			found = found || browser.ID == state.ID
		}
		if !found {
			state.Choices = append(state.Choices, browserChoice{
				ID: state.ID, Label: "Unavailable — " + state.ID, Unavailable: true,
			})
		}
		parent := qt.NewQModelIndex()
		defer parent.Delete()
		index := model.Index(0, 0, parent)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		model.DataChanged(index, index)
		if b.changed != nil {
			b.changed()
		}
	}
	model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if b.stopped || state.Busy || b.sourcePending || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		command := value.ToString()
		var sourceCommand struct {
			Action string `json:"action"`
			ID     string `json:"id"`
			URL    string `json:"url"`
		}
		if json.Unmarshal([]byte(command), &sourceCommand) == nil && sourceCommand.Action != "" {
			if sourceCommand.Action != "open-license-source" || b.sourcePending ||
				!b.openApprovedLicenseSource(sourceCommand.ID, sourceCommand.URL, report) {
				return false
			}
			b.refresh()
			return true
		}
		id := value.ToString()
		if !state.Ready {
			return false
		}
		valid := id == ""
		for _, browser := range b.browsers.Snapshot().Choices {
			valid = valid || browser.ID == id
		}
		if !valid || id == state.ID {
			b.refresh()
			return false
		}
		state.Busy = true
		b.refresh()
		b.worker.Add(1)
		go func() {
			defer b.worker.Done()
			saveErr := b.preference.Save(ctx, id)
			mainthread.Start(func() {
				if b.stopped {
					return
				}
				state.Busy = false
				state.Error = ""
				if saveErr != nil {
					report("Could not save the default browser", saveErr)
				}
				b.refresh()
			})
		}()
		return true
	})
	b.refresh()
	engine.RootContext().SetContextProperty("defaultBrowserState", model.QObject)
	return b
}

func (b *browserSettings) openApprovedLicenseSource(id, address string, report func(string, error)) bool {
	components, err := licenses.Load()
	if err != nil {
		report("Could not load license source information", err)
		return false
	}
	approved := false
	for _, component := range components {
		if component.ID != id {
			continue
		}
		for _, source := range component.URLs {
			if source == address {
				approved = true
				break
			}
		}
		break
	}
	parsed, err := url.Parse(address)
	if !approved || err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
		parsed.Host == "" || parsed.User != nil {
		return false
	}
	if b.stopped || b.sourcePending {
		return false
	}
	if b.preference == nil {
		report("Open Browser Settings and choose an available default browser",
			fmt.Errorf("browser settings are unavailable"))
		return false
	}
	b.sourcePending = true
	ctx, cancel := context.WithTimeout(b.ctx, desktop.HandoffTimeout)
	b.worker.Add(1)
	go func() {
		defer b.worker.Done()
		defer cancel()
		request := desktop.URLRequest{
			DefaultBrowserID: b.preference.ID(), Generation: b.browsers.Snapshot().Generation, URL: address,
		}
		_, openErr := b.browsers.Open(ctx, request)
		mainthread.Start(func() {
			if b.stopped {
				return
			}
			b.sourcePending = false
			if openErr != nil && b.ctx.Err() == nil {
				report("Could not open license source", openErr)
			}
			b.refresh()
		})
	}()
	return true
}

func (b *browserSettings) stop() {
	b.stopped = true
	b.cancel()
	b.worker.Wait()
	if b.preference != nil {
		if err := b.preference.Close(context.Background()); err != nil {
			b.publisher.Create(notifications.Message{
				Source: "browser", Group: "close", Severity: notifications.Error,
				Title: "Could not close browser settings", SessionDetails: err.Error(),
			})
		}
	}
}
