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
	"runix/internal/secretstorage"
)

type networkSettingsSnapshot struct {
	Revision            uint64                   `json:"revision"`
	Busy                bool                     `json:"busy"`
	Config              networksettings.Config   `json:"config"`
	Endpoint            networksettings.Endpoint `json:"endpoint"`
	HasProfile          bool                     `json:"has_profile"`
	Summary             string                   `json:"summary"`
	AuthAvailable       bool                     `json:"auth_available"`
	HasPassword         bool                     `json:"has_password"`
	Warning             string                   `json:"warning"`
	Error               string                   `json:"error"`
	FieldErrors         map[string]string        `json:"field_errors"`
	InvalidSubmit       uint64                   `json:"invalid_submit"`
	Saved               uint64                   `json:"saved"`
	ConnectionChecked   bool                     `json:"connection_checked"`
	TestResult          string                   `json:"test_result"`
	SecretMode          string                   `json:"secret_mode"`
	SecretRequestedMode string                   `json:"secret_requested_mode"`
	SecretBusy          bool                     `json:"secret_busy"`
	SecretError         string                   `json:"secret_error"`
	SecretWarning       string                   `json:"secret_warning"`
}

type networkSettingsCommand struct {
	Action         string                   `json:"action"`
	Revision       uint64                   `json:"revision"`
	Config         networksettings.Config   `json:"config"`
	Endpoint       networksettings.Endpoint `json:"endpoint"`
	Username       string                   `json:"username"`
	Activate       bool                     `json:"activate"`
	Password       string                   `json:"password"`
	ClearPassword  bool                     `json:"clear_password"`
	Authentication bool                     `json:"authentication"`
	Active         bool                     `json:"active"`
}

type networkSettings struct {
	manager          *networksettings.Manager
	secrets          *secretstorage.Manager
	publisher        notifications.Publisher
	ctx              context.Context
	cancel           context.CancelFunc
	workers          sync.WaitGroup
	model            *qt.QAbstractListModel
	stopped          bool
	active           bool
	firstShowStarted bool
	state            networkSettingsSnapshot
	encoded          string
}

const (
	networkSnapshotRole = int(qt.UserRole) + 1 + iota
	networkCommandRole
)

func installNetworkSettings(
	engine *qml.QQmlApplicationEngine, manager *networksettings.Manager, secrets *secretstorage.Manager,
	publisher notifications.Publisher,
) *networkSettings {
	ctx, cancel := context.WithCancel(context.Background())
	o := &networkSettings{
		manager: manager, secrets: secrets, publisher: publisher, ctx: ctx, cancel: cancel,
		model: qt.NewQAbstractListModel(),
		state: networkSettingsSnapshot{
			Busy: true, Config: networksettings.Config{Mode: "system"},
			SecretMode: secrets.Mode(), SecretRequestedMode: secrets.Mode(), SecretWarning: secrets.Warning(),
		},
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
		if command.Action == "foreground" {
			o.firstShow()
			return true
		}
		if command.Action == "secret-mode" || command.Action == "unlock" {
			if o.state.SecretBusy || o.state.Busy ||
				command.Action == "secret-mode" && command.Config.Mode != "system" &&
					command.Config.Mode != "local" {
				return false
			}
			if command.Action == "secret-mode" && command.Config.Mode == o.state.SecretMode {
				return true
			}
			o.secretWork(command)
			return true
		}
		if command.Action == "active" {
			o.active = command.Active
			return true
		}
		if !o.active || o.state.Busy || o.state.SecretBusy || command.Revision != o.state.Revision {
			return false
		}
		if command.Action != "save" && command.Action != "mode" &&
			command.Action != "check" && command.Action != "validate" && command.Action != "test-connection" {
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
		if command.Action == "save" || command.Action == "validate" || command.Action == "test-connection" {
			o.state.FieldErrors = nil
			o.state.TestResult = ""
			mode := o.state.Config.Mode
			if command.Activate {
				mode = "custom"
			}
			config, field, err := command.Endpoint.Config(mode, command.Username)
			if err == nil && command.Endpoint == o.state.Endpoint && o.state.HasProfile {
				// Preserve valid URL spelling (including an omitted port or trailing slash).
				config.URL = o.state.Config.URL
			}
			message := ""
			if err != nil {
				message = err.Error()
			}
			if message == "" && command.Authentication && command.Username == "" {
				field, message = "username", "Enter a username"
			}
			if message == "" && command.Authentication && command.Password == "" && !o.state.HasPassword {
				field, message = "password", "Enter a password"
			}
			if message == "" {
				field, err = o.manager.ValidateDraft(config, command.Password, command.ClearPassword)
				if err != nil {
					message = err.Error()
				}
			}
			if message != "" {
				o.state.FieldErrors = map[string]string{field: message}
			}
			if command.Action == "validate" || message != "" {
				if command.Action != "validate" {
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

func (o *networkSettings) firstShow() {
	if o.firstShowStarted || o.stopped {
		return
	}
	o.firstShowStarted = true
	o.state.SecretBusy = true
	o.state.SecretError = ""
	o.publish()
	o.workers.Add(1)
	go func() {
		defer o.workers.Done()
		err := o.secrets.FirstShow(o.ctx)
		state, stateErr := o.manager.State(o.ctx)
		if err == nil {
			err = stateErr
		}
		mainthread.Start(func() {
			if o.stopped {
				return
			}
			o.state.SecretBusy = false
			o.state.SecretMode = o.secrets.Mode()
			o.state.SecretWarning = o.secrets.Warning()
			if err != nil {
				o.state.SecretError = err.Error()
			} else {
				o.applyManagerState(state)
			}
			if err != nil && o.publisher != nil {
				o.publisher.Create(notifications.Message{
					Source: "settings", Group: "secret-storage", Severity: notifications.Warning,
					Title: "Secret storage needs attention", Message: err.Error(), SessionDetails: err.Error(),
				})
			}
			o.publish()
		})
	}()
}

func (o *networkSettings) secretWork(command networkSettingsCommand) {
	o.state.SecretBusy = true
	if command.Action == "secret-mode" {
		o.state.SecretRequestedMode = command.Config.Mode
	}
	o.state.SecretError = ""
	o.publish()
	o.workers.Add(1)
	go func() {
		defer o.workers.Done()
		var err error
		if command.Action == "secret-mode" {
			err = o.secrets.SetMode(o.ctx, command.Config.Mode)
		} else {
			err = o.secrets.Unlock(o.ctx)
		}
		state, stateErr := o.manager.State(o.ctx)
		if err == nil {
			err = stateErr
		}
		mainthread.Start(func() {
			if o.stopped {
				return
			}
			o.state.SecretBusy = false
			o.state.SecretMode = o.secrets.Mode()
			o.state.SecretRequestedMode = o.state.SecretMode
			o.state.SecretWarning = o.secrets.Warning()
			if err != nil {
				o.state.SecretError = err.Error()
			} else {
				o.applyManagerState(state)
			}
			if err != nil && command.Action == "secret-mode" && o.publisher != nil {
				o.publisher.Create(notifications.Message{
					Source: "settings", Group: "secret-storage", Severity: notifications.Error,
					Title: "Could not change secret storage", Message: err.Error(), SessionDetails: err.Error(),
				})
			}
			o.publish()
		})
	}()
}

func (o *networkSettings) applyManagerState(state networksettings.State) {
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
		if command.Action == "test-connection" {
			checked := command.Config
			checked.Mode = "custom"
			err = networksettings.CheckConnection(o.ctx, checked)
		}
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
			o.applyManagerState(state)
			if err == nil && command.Action == "test-connection" {
				o.state.TestResult = "Server connection succeeded. Forwarding and login were not tested."
			}
			if err == nil && command.Action == "save" {
				o.state.Saved++
				o.state.ConnectionChecked = !command.ClearPassword
			}
			if err != nil {
				message := "Could not save proxy settings. " +
					"Check the runix database and secret storage, then try again."
				if errors.Is(err, networksettings.ErrConnection) {
					message = networksettings.ErrConnection.Error()
					o.state.FieldErrors = map[string]string{"host": networksettings.ErrConnection.Error()}
					o.state.InvalidSubmit++
				}
				o.state.Error = message
				if errors.Is(err, networksettings.ErrValidation) {
					o.state.Error = err.Error()
				}
				for _, storageErr := range []error{
					secretstorage.ErrUnavailable, secretstorage.ErrCollection,
					secretstorage.ErrLocked, secretstorage.ErrCancelled,
				} {
					if errors.Is(err, storageErr) {
						message = storageErr.Error()
						o.state.Error = message
						break
					}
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
