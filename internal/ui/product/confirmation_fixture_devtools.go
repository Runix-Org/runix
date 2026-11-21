//go:build devtools

package product

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
	"runix/internal/notifications"
)

// installConfirmationFixtures is available only behind the explicitly enabled private debug socket.
// It exercises real request admission and publication; it never performs a business operation.
func installConfirmationFixtures(engine *qml.QQmlApplicationEngine,
	service *confirmation.Service, publisher *notifications.Service,
) func() {
	model := qt.NewQAbstractListModel2(engine.QObject)
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	var cancel context.CancelFunc
	var result <-chan confirmation.Outcome
	state := struct {
		ID      uint64               `json:"id"`
		Outcome confirmation.Outcome `json:"outcome"`
		Error   string               `json:"error"`
	}{}
	publish := func() {
		parent := qt.NewQModelIndex()
		defer parent.Delete()
		index := model.Index(0, 0, parent)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		model.DataChanged(index, index)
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
	model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		encoded, _ := json.Marshal(state)
		return qt.NewQVariant14(string(encoded))
	})
	model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command struct {
			Action string `json:"action"`
			Long   bool   `json:"long"`
		}
		if err := json.Unmarshal([]byte(value.ToString()), &command); err != nil {
			return false
		}
		switch command.Action {
		case "cancel-source":
			if cancel != nil {
				cancel()
			}
		case "notify", "notify-settings":
			var actions []notifications.Action
			if command.Action == "notify-settings" {
				actions = currencySettingsAction()
			}
			publisher.Create(notifications.Message{
				Source: "confirmation-fixture", Group: "live", Severity: notifications.Info,
				Title: "Fixture update", Message: "The confirmation keeps keyboard focus.", Actions: actions,
			})
		case "default", "warning", "destructive":
			if result != nil {
				return false
			}
			kind, icon := confirmation.Default, confirmation.InfoIcon
			switch command.Action {
			case "warning":
				kind, icon = confirmation.Warning, confirmation.WarningIcon
			case "destructive":
				kind, icon = confirmation.Destructive, confirmation.DeleteIcon
			}
			message := "This private fixture changes no saved data."
			information := ""
			if command.Long {
				message = strings.Repeat("A long plain-text consequence remains readable. ", 12)
				information = strings.Repeat("LongUnbrokenFixtureInformation", 24)
			}
			ctx, stop := context.WithCancel(context.Background())
			ticket, err := service.Submit(ctx, confirmation.Request{
				Source: "private-confirmation-fixture", Kind: kind, Icon: icon,
				Title: "Confirm fixture action?", Message: message, Information: information,
				CancelLabel: "Cancel", ConfirmLabel: "Run fixture", InitialAction: confirmation.ConfirmAction,
			})
			state.ID, state.Outcome, state.Error = ticket.ID, 0, ""
			if err != nil {
				stop()
				state.Error = err.Error()
			} else {
				cancel, result = stop, ticket.Result
			}
		default:
			return false
		}
		publish()
		return true
	})
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		if result == nil {
			return
		}
		select {
		case outcome := <-result:
			state.Outcome = outcome
			result = nil
			cancel()
			cancel = nil
			publish()
		default:
		}
	})
	timer.Start(20)
	engine.RootContext().SetContextProperty("confirmationFixtureState", model.QObject)
	return func() {
		timer.Stop()
		if cancel != nil {
			cancel()
		}
	}
}
