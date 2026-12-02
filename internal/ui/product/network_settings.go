package product

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/networksettings"
	"runix/internal/notifications"
)

type networkSettingsSnapshot struct {
	Revision          uint64                   `json:"revision"`
	Busy              bool                     `json:"busy"`
	Config            networksettings.Config   `json:"config"`
	Endpoint          networksettings.Endpoint `json:"endpoint"`
	HasProfile        bool                     `json:"has_profile"`
	Summary           string                   `json:"summary"`
	AuthAvailable     bool                     `json:"auth_available"`
	HasPassword       bool                     `json:"has_password"`
	Warning           string                   `json:"warning"`
	Error             string                   `json:"error"`
	FieldErrors       map[string]string        `json:"field_errors"`
	InvalidSubmit     uint64                   `json:"invalid_submit"`
	Saved             uint64                   `json:"saved"`
	ConnectionChecked bool                     `json:"connection_checked"`
}

type networkSettingsCommand struct {
	Action        string                   `json:"action"`
	Revision      uint64                   `json:"revision"`
	Config        networksettings.Config   `json:"config"`
	Endpoint      networksettings.Endpoint `json:"endpoint"`
	Username      string                   `json:"username"`
	Activate      bool                     `json:"activate"`
	Password      string                   `json:"password"`
	ClearPassword bool                     `json:"clear_password"`
	Active        bool                     `json:"active"`
}

type networkSettings struct {
	manager   *networksettings.Manager
	publisher notifications.Publisher
	ctx       context.Context
	cancel    context.CancelFunc
	workers   sync.WaitGroup
	model     *qt.QAbstractListModel
	stopped   bool
	active    bool
	state     networkSettingsSnapshot
	encoded   string
}

const (
	networkSnapshotRole = int(qt.UserRole) + 1 + iota
	networkCommandRole
)

func installNetworkSettings(
	engine *qml.QQmlApplicationEngine, manager *networksettings.Manager, publisher notifications.Publisher,
) *networkSettings {
	ctx, cancel := context.WithCancel(context.Background())
	o := &networkSettings{
		manager: manager, publisher: publisher, ctx: ctx, cancel: cancel, model: qt.NewQAbstractListModel(),
		state: networkSettingsSnapshot{Busy: true, Config: networksettings.Config{Mode: "system"}},
	}
	o.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	o.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{networkSnapshotRole: []byte("snapshot"), networkCommandRole: []byte("command")}
	})
	o.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	o.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != networkSnapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(o.encoded)
	})
	o.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if o.stopped || !index.IsValid() || index.Row() != 0 || role != networkCommandRole {
			return false
		}
		var command networkSettingsCommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		if command.Action == "active" {
			o.active = command.Active
			return true
		}
		if !o.active || o.state.Busy || command.Revision != o.state.Revision {
			return false
		}
		if command.Action != "save" && command.Action != "mode" &&
			command.Action != "check" && command.Action != "validate" {
			return false
		}
		if command.Action == "mode" {
			mode := command.Config.Mode
			if mode != "system" && mode != "direct" && mode != "custom" {
				return false
			}
			if mode == o.state.Config.Mode {
				return true
			}
			if mode == "custom" && !o.state.HasProfile {
				return false
			}
			command.Config = o.state.Config
			command.Config.Mode = mode
		}
		if command.Action == "save" || command.Action == "validate" {
			o.state.FieldErrors = nil
			mode := o.state.Config.Mode
			if command.Activate {
				mode = "custom"
			}
			config, field, err := command.Endpoint.Config(mode, command.Username)
			if err == nil && command.Endpoint == o.state.Endpoint && o.state.HasProfile {
				// Preserve valid legacy spelling (including an omitted port or trailing slash).
				config.URL = o.state.Config.URL
			}
			if err == nil {
				field, err = o.manager.ValidateDraft(config, command.Password, command.ClearPassword)
			}
			if err != nil {
				o.state.FieldErrors = map[string]string{field: err.Error()}
			}
			if command.Action == "validate" || err != nil {
				if command.Action == "save" {
					o.state.InvalidSubmit++
				}
				o.publish()
				return true
			}
			command.Config = config
		}
		o.state.Busy, o.state.Error = true, ""
		o.publish()
		o.work(command)
		return true
	})
	o.publish()
	engine.RootContext().SetContextProperty("networkSettingsState", o.model.QObject)
	o.work(networkSettingsCommand{Action: "check"})
	return o
}

func (o *networkSettings) publish() {
	o.state.Revision++
	data, _ := json.Marshal(o.state)
	o.encoded = string(data)
	parent := qt.NewQModelIndex()
	index := o.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	o.model.DataChanged(index, index)
	index.Delete()
	parent.Delete()
}

func (o *networkSettings) work(command networkSettingsCommand) {
	o.workers.Add(1)
	go func() {
		defer o.workers.Done()
		var err error
		if command.Action == "save" || command.Action == "mode" {
			if !command.ClearPassword && (command.Action == "save" || command.Config.Mode == "custom") {
				// An inactive profile is checked in isolation without activating it.
				checked := command.Config
				checked.Mode = "custom"
				err = networksettings.CheckConnection(o.ctx, checked)
			}
			if err == nil {
				err = o.manager.Save(o.ctx, command.Config, command.Password, command.ClearPassword)
			}
		}
		command.Password = ""
		state, stateErr := o.manager.State(o.ctx)
		if err == nil {
			err = stateErr
		}
		mainthread.Start(func() {
			if o.stopped {
				return
			}
			o.state.Busy = false
			o.state.Config = state.Config
			o.state.Endpoint = networksettings.ParseEndpoint(state.Config)
			_, _, profileErr := o.state.Endpoint.Config("custom", state.Config.Username)
			o.state.HasProfile = state.Config.URL != "" && profileErr == nil
			o.state.Summary = "No saved custom proxy"
			if o.state.HasProfile {
				o.state.Summary = state.Config.URL
				if state.Config.Username != "" {
					o.state.Summary += " · Authentication configured"
				}
			}
			o.state.AuthAvailable, o.state.HasPassword = state.AuthAvailable, state.HasPassword
			o.state.Warning = state.Warning
			if err == nil && command.Action == "save" {
				o.state.Saved++
				o.state.ConnectionChecked = !command.ClearPassword
			}
			if err != nil {
				message := "Could not save proxy settings. " +
					"Check the configuration file and Secret Service, then try again."
				if errors.Is(err, networksettings.ErrConnection) {
					message = networksettings.ErrConnection.Error()
					o.state.FieldErrors = map[string]string{"host": networksettings.ErrConnection.Error()}
					o.state.InvalidSubmit++
				}
				o.state.Error = message
				if errors.Is(err, networksettings.ErrValidation) {
					o.state.Error = err.Error()
				}
				if o.publisher != nil && !errors.Is(err, networksettings.ErrValidation) {
					o.publisher.Create(notifications.Message{
						Source: "proxy", Group: "settings", Severity: notifications.Error,
						Title: "Could not update proxy settings", Message: message, SessionDetails: err.Error(),
					})
				}
			}
			o.publish()
		})
	}()
}

func (o *networkSettings) stop() {
	if o.stopped {
		return
	}
	o.stopped = true
	o.cancel()
	o.workers.Wait()
}

func (o *networkSettings) delete() {
	o.stop()
	o.model.Delete()
}
