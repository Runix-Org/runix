package portalhotkey

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/suite"

	"runix/internal/hotkeysettings"
	"runix/internal/waylandhotkey"
)

type portalControllerSuite struct{ suite.Suite }

func TestPortalControllerSuite(t *testing.T) { suite.Run(t, new(portalControllerSuite)) }

func (s *portalControllerSuite) TestPortalCancellationPersistsIntentAndPreventsStartupPrompt() {
	fixture := newPortalFixture(s.T(), 2)
	fixture.responseBeforeReturn = true
	fixture.bindResponseCode = 1
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	directory := filepath.Join(root, "runix")
	s.Require().NoError(os.Mkdir(directory, 0o700))
	assignment := hotkeysettings.Assignment{
		Action: "toggle", Enabled: true, Activation: "press",
		Preferred: &waylandhotkey.Trigger{
			Kind:     waylandhotkey.TriggerKeyboard,
			Keyboard: waylandhotkey.Combination{Keysym: 'p', Modifiers: waylandhotkey.Super},
		},
	}
	assignment.ID = assignment.BindingID()
	data, err := json.Marshal(struct {
		Version     int                         `json:"version"`
		Assignments []hotkeysettings.Assignment `json:"assignments"`
	}{Version: 4, Assignments: []hotkeysettings.Assignment{assignment}})
	s.Require().NoError(err)
	path := filepath.Join(directory, "hotkeys.json")
	s.Require().NoError(os.WriteFile(path, data, 0o600))

	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend)
	s.T().Cleanup(controller.Close)
	started := controller.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: false})
	s.False(started.Pending)
	s.Zero(fixture.listCalls.Load())
	s.Zero(fixture.bindCalls.Load())
	s.True(started.CheckAgain)
	snapshot := controller.Run(ctx, hotkeysettings.UICommand{Action: "check", Target: assignment})
	s.True(snapshot.Pending)
	actual := s.complete(ctx, controller)
	s.False(actual.Pending)
	s.Equal(hotkeysettings.ResultCancelled, actual.State)
	s.False(actual.ErrorEvent, "cancellation is not a technical-error notification")
	savedBytes, err := os.ReadFile(path)
	s.Require().NoError(err)
	var saved struct {
		Assignments []hotkeysettings.Assignment `json:"assignments"`
	}
	s.Require().NoError(json.Unmarshal(savedBytes, &saved))
	s.Require().Len(saved.Assignments, 1)
	s.Equal(assignment.Preferred, saved.Assignments[0].Preferred)
	s.Equal(string(hotkeysettings.ResultCancelled), saved.Assignments[0].RetryReason)
	controller.Close()
	s.Require().NoError(backend.Close())

	restartedBackend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = restartedBackend.Close() })
	restarted := hotkeysettings.NewController(restartedBackend)
	s.T().Cleanup(restarted.Close)
	actual = restarted.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: true})
	s.False(actual.Pending, "saved cancellation must not start another system dialog")
	s.Equal(hotkeysettings.ResultCancelled, actual.State)
	s.True(actual.CheckAgain)
	afterRestart, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(savedBytes, afterRestart)
}

func (s *portalControllerSuite) TestHiddenStartupDoesNotBindPortalAssignments() {
	fixture := newPortalFixture(s.T(), 2)
	assignment := portalAssignment("toggle", "", "")
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	directory := filepath.Join(root, "runix")
	s.Require().NoError(os.Mkdir(directory, 0o700))
	data, err := json.Marshal(struct {
		Version     int                         `json:"version"`
		Assignments []hotkeysettings.Assignment `json:"assignments"`
	}{Version: 4, Assignments: []hotkeysettings.Assignment{assignment}})
	s.Require().NoError(err)
	s.Require().NoError(os.WriteFile(filepath.Join(directory, "hotkeys.json"), data, 0o600))
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend)
	s.T().Cleanup(controller.Close)
	snapshot := controller.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: true})
	s.False(snapshot.Pending)
	s.Zero(fixture.listCalls.Load())
	s.Zero(fixture.bindCalls.Load())
	s.Equal(assignment.Preferred, snapshot.Targets[0].Preferred)
	s.Equal(hotkeysettings.ResultUnassigned, snapshot.Targets[0].State)
	s.True(snapshot.Targets[0].CheckAgain)
}

func (s *portalControllerSuite) TestRemovingPortalAssignmentDoesNotReconcileSession() {
	fixture := newPortalFixture(s.T(), 2)
	assignment := portalAssignment("command", "runix", "settings")
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	directory := filepath.Join(root, "runix")
	s.Require().NoError(os.Mkdir(directory, 0o700))
	data, err := json.Marshal(struct {
		Version     int                         `json:"version"`
		Assignments []hotkeysettings.Assignment `json:"assignments"`
	}{Version: 4, Assignments: []hotkeysettings.Assignment{assignment}})
	s.Require().NoError(err)
	s.Require().NoError(os.WriteFile(filepath.Join(directory, "hotkeys.json"), data, 0o600))
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend)
	s.T().Cleanup(controller.Close)
	controller.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: true})
	controller.Run(ctx, hotkeysettings.UICommand{Action: "check", Target: assignment})
	s.complete(ctx, controller)
	s.Equal(int32(1), fixture.bindCalls.Load())
	removed := controller.Run(ctx, hotkeysettings.UICommand{Action: "remove", Target: assignment})
	s.False(removed.Pending)
	s.Equal(int32(1), fixture.bindCalls.Load(), "removal must not reconcile the Portal set")
	s.Empty(removed.Assignments)
}

func (s *portalControllerSuite) TestIdlePortalSessionClosureRemainsVisible() {
	fixture := newPortalFixture(s.T(), 2)
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend)
	s.T().Cleanup(controller.Close)
	controller.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: true})
	s.Require().NoError(fixture.conn.Emit(fixtureSession, portalClosed, map[string]dbus.Variant{}))
	snapshot := controller.Observe(ctx, s.event(ctx, backend))
	s.Equal("closed_by_policy", snapshot.ConnectionStatus)
	s.Equal("portal_session_closed", snapshot.SessionStatus)
	s.Equal("portal_session_closed", snapshot.RecoveryEvents[0].Code)
	s.Zero(fixture.bindCalls.Load())
}

func (s *portalControllerSuite) complete(ctx context.Context,
	controller *hotkeysettings.Controller,
) hotkeysettings.UISnapshot {
	select {
	case completion := <-controller.Completions():
		return controller.Complete(completion)
	case <-ctx.Done():
		s.Require().NoError(ctx.Err(), "portal operation did not complete")
		return hotkeysettings.UISnapshot{}
	}
}

func (s *portalControllerSuite) TestPrivatePortalDispatchChangesAndDisableUseCommittedTarget() {
	fixture := newPortalFixture(s.T(), 2)
	toggle := portalAssignment("toggle", "", "")
	command := portalAssignment("command", "runix", "settings")
	command.Preferred.Keyboard.Keysym = 's'
	fixture.shortcuts = []shortcut{
		{ID: toggle.ID, Properties: map[string]dbus.Variant{"trigger_description": dbus.MakeVariant("System choice")}},
		{ID: command.ID},
	}
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	directory := filepath.Join(root, "runix")
	s.Require().NoError(os.Mkdir(directory, 0o700))
	data, err := json.Marshal(struct {
		Version     int                         `json:"version"`
		Assignments []hotkeysettings.Assignment `json:"assignments"`
	}{Version: 4, Assignments: []hotkeysettings.Assignment{toggle, command}})
	s.Require().NoError(err)
	path := filepath.Join(directory, "hotkeys.json")
	s.Require().NoError(os.WriteFile(path, data, 0o600))
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend)
	s.T().Cleanup(controller.Close)
	started := controller.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: false})
	s.Zero(fixture.listCalls.Load())
	s.Zero(fixture.bindCalls.Load())
	s.False(started.Pending)
	controller.Run(ctx, hotkeysettings.UICommand{Action: "check", Target: toggle})
	actual := s.complete(ctx, controller)
	s.Require().Len(actual.Targets, 2)
	s.Equal(int32(1), fixture.bindCalls.Load())
	s.Equal(hotkeysettings.ResultRegistered, actual.Targets[0].State)
	s.Equal("System choice", actual.Targets[0].Description)
	s.Nil(actual.Targets[0].Effective)
	s.Empty(actual.Targets[1].Description)
	pressed := 0
	var lease func() bool
	controller.SetDispatcher(func(target hotkeysettings.Assignment, activation hotkeysettings.ActivationContext,
		valid func() bool,
	) {
		if activation.Phase != "pressed" {
			return
		}
		s.Equal(toggle.ID, target.ID)
		s.Equal("private-token", activation.Opaque)
		lease = valid
		pressed++
	})
	options := map[string]dbus.Variant{"activation_token": dbus.MakeVariant("private-token")}
	s.Require().NoError(fixture.emit("Activated", fixtureSession, toggle.ID, uint64(7), options))
	activation := s.event(ctx, backend)
	controller.Observe(ctx, activation)
	s.Equal(1, pressed)
	s.Require().NotNil(lease)
	s.True(lease())
	controller.Observe(ctx, activation)
	s.Equal(1, pressed, "repeated press must not queue another command")
	s.Require().NoError(fixture.emit("Deactivated", fixtureSession, toggle.ID, uint64(8), map[string]dbus.Variant{}))
	controller.Observe(ctx, s.event(ctx, backend))
	s.Equal(1, pressed, "release must not execute a command")
	s.Require().NoError(fixture.emit("ShortcutsChanged", fixtureSession, []shortcut{
		{
			ID:         command.ID,
			Properties: map[string]dbus.Variant{"trigger_description": dbus.MakeVariant("External choice")},
		},
	}))
	actual = controller.Observe(ctx, s.event(ctx, backend))
	s.Equal("System choice", actual.Targets[0].Description)
	s.Equal("External choice", actual.Targets[1].Description)
	unchanged, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(data, unchanged, "system choices and activation tokens must not replace saved preferences")
	actual = controller.Run(ctx, hotkeysettings.UICommand{Action: "disable", Target: toggle})
	s.False(lease(), "disable invalidates already queued GUI work immediately")
	controller.Observe(ctx, activation)
	s.Equal(1, pressed)
	s.False(actual.Pending)
	s.Equal(int32(1), fixture.bindCalls.Load(), "disable must not reconcile the Portal set")
	s.Equal(hotkeysettings.ResultDisabled, actual.Targets[0].State)
	s.Equal(hotkeysettings.ResultRegistered, actual.Targets[1].State)
	s.Require().NoError(fixture.conn.Emit(fixtureSession, portalClosed, map[string]dbus.Variant{}))
	actual = controller.Observe(ctx, s.event(ctx, backend))
	s.Equal("closed_by_policy", actual.ConnectionStatus)
	s.Equal("portal_session_closed", actual.SessionStatus)
	for actual.Targets[1].State != hotkeysettings.ResultRevoked {
		actual = controller.Observe(ctx, s.event(ctx, backend))
	}
	s.Equal(hotkeysettings.ResultRevoked, actual.Targets[1].State)
	saved, err := os.ReadFile(path)
	s.Require().NoError(err)
	var document struct {
		Assignments []hotkeysettings.Assignment `json:"assignments"`
	}
	s.Require().NoError(json.Unmarshal(saved, &document))
	s.Require().Len(document.Assignments, 2)
	s.False(document.Assignments[0].Enabled)
	s.Equal(string(hotkeysettings.ResultRevoked), document.Assignments[1].RetryReason)
}

func (s *portalControllerSuite) event(ctx context.Context, backend *Backend) hotkeysettings.Event {
	select {
	case event, open := <-backend.Events():
		s.Require().True(open, "portal event stream closed")
		return event
	case <-ctx.Done():
		s.Require().NoError(ctx.Err(), "portal event did not arrive")
		return hotkeysettings.Event{}
	}
}
