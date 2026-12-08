package portalhotkey

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/suite"

	"runix/internal/datadb"
	"runix/internal/hotkeysettings"
	"runix/internal/preferences"
	"runix/internal/waylandhotkey"
)

func portalValues(t *testing.T, assignments []hotkeysettings.Assignment) preferences.Values {
	t.Helper()
	root := t.TempDir()
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: root, Home: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = data.Close(context.Background()) })
	values := preferences.NewDatabase(data)
	if assignments == nil {
		assignments = []hotkeysettings.Assignment{}
	}
	raw, err := json.Marshal(assignments)
	if err != nil {
		t.Fatal(err)
	}
	if err := values.Update(func(all map[string]json.RawMessage) error {
		all[hotkeysettings.AssignmentsKey] = raw
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return values
}

type portalControllerSuite struct{ suite.Suite }

func TestPortalControllerSuite(t *testing.T) { suite.Run(t, new(portalControllerSuite)) }

func (s *portalControllerSuite) TestPortalCancellationPersistsIntentAndPreventsStartupPrompt() {
	fixture := newPortalFixture(s.T(), 2)
	fixture.responseBeforeReturn = true
	fixture.bindResponseCode = 1
	assignment := hotkeysettings.Assignment{
		Action: "toggle", Enabled: true, Activation: "press",
		Preferred: &waylandhotkey.Trigger{
			Kind:     waylandhotkey.TriggerKeyboard,
			Keyboard: waylandhotkey.Combination{Keysym: 'p', Modifiers: waylandhotkey.Super},
		},
	}
	assignment.ID = assignment.BindingID()
	values := portalValues(s.T(), []hotkeysettings.Assignment{assignment})
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend, values)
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
	savedBytes, err := values.Read()
	s.Require().NoError(err)
	var saved []hotkeysettings.Assignment
	s.Require().NoError(json.Unmarshal(savedBytes[hotkeysettings.AssignmentsKey], &saved))
	s.Require().Len(saved, 1)
	s.Equal(assignment.Preferred, saved[0].Preferred)
	s.Equal(string(hotkeysettings.ResultCancelled), saved[0].RetryReason)
	controller.Close()
	s.Require().NoError(backend.Close())

	restartedBackend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = restartedBackend.Close() })
	restarted := hotkeysettings.NewController(restartedBackend, values)
	s.T().Cleanup(restarted.Close)
	actual = restarted.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: true})
	s.False(actual.Pending, "saved cancellation must not start another system dialog")
	s.Equal(hotkeysettings.ResultCancelled, actual.State)
	s.True(actual.CheckAgain)
	afterRestart, err := values.Read()
	s.Require().NoError(err)
	s.Equal(savedBytes[hotkeysettings.AssignmentsKey], afterRestart[hotkeysettings.AssignmentsKey])
}

func (s *portalControllerSuite) TestHiddenStartupDoesNotBindPortalAssignments() {
	fixture := newPortalFixture(s.T(), 2)
	assignment := portalAssignment("toggle", "", "")
	values := portalValues(s.T(), []hotkeysettings.Assignment{assignment})
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend, values)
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
	values := portalValues(s.T(), []hotkeysettings.Assignment{assignment})
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend, values)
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
	values := portalValues(s.T(), nil)
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend, values)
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
	values := portalValues(s.T(), []hotkeysettings.Assignment{toggle, command})
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend, values)
	s.T().Cleanup(controller.Close)
	started := controller.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: false})
	s.Zero(fixture.listCalls.Load())
	s.Zero(fixture.bindCalls.Load())
	s.False(started.Pending)
	controller.Run(ctx, hotkeysettings.UICommand{Action: "check", Target: toggle})
	actual := s.complete(ctx, controller)
	s.Require().Len(actual.Targets, 2)
	s.Equal(int32(1), fixture.bindCalls.Load())
	s.Equal(hotkeysettings.ResultUnconfirmed, actual.Targets[0].State)
	s.Equal(hotkeysettings.ResultRegistered, actual.Targets[0].Registration)
	s.Equal("System choice", actual.Targets[0].Description)
	s.Nil(actual.Targets[0].Effective)
	pressed := 0
	controller.SetDispatcher(func(_ hotkeysettings.Assignment, activation hotkeysettings.ActivationContext,
		_ func() bool,
	) {
		if activation.Phase == "pressed" {
			pressed++
		}
	})
	options := map[string]dbus.Variant{"activation_token": dbus.MakeVariant("private-token")}
	s.Require().NoError(fixture.emit("Activated", fixtureSession, toggle.ID, uint64(7), options))
	activation := s.event(ctx, backend)
	controller.Observe(ctx, activation)
	s.Zero(pressed, "opaque Portal evidence must not authorize dispatch")
	controller.Observe(ctx, activation)
	s.Zero(pressed, "repeated press must not queue another command")
	s.Require().NoError(fixture.emit("Deactivated", fixtureSession, toggle.ID, uint64(8), map[string]dbus.Variant{}))
	controller.Observe(ctx, s.event(ctx, backend))
	s.Zero(pressed, "release must not execute a command")
	s.Require().NoError(fixture.emit("ShortcutsChanged", fixtureSession, []shortcut{
		{
			ID:         command.ID,
			Properties: map[string]dbus.Variant{"trigger_description": dbus.MakeVariant("External choice")},
		},
	}))
	actual = controller.Observe(ctx, s.event(ctx, backend))
	s.Equal(hotkeysettings.ResultUnconfirmed, actual.Targets[1].State)
	s.Equal("System choice", actual.Targets[0].Description)
	s.Equal("External choice", actual.Targets[1].Description)
	unchanged, err := values.Read()
	s.Require().NoError(err)
	var persisted []hotkeysettings.Assignment
	s.Require().NoError(json.Unmarshal(unchanged[hotkeysettings.AssignmentsKey], &persisted))
	s.Equal([]hotkeysettings.Assignment{toggle, command}, persisted)
	actual = controller.Run(ctx, hotkeysettings.UICommand{Action: "disable", Target: toggle})
	controller.Observe(ctx, activation)
	s.Zero(pressed)
	s.False(actual.Pending)
	s.Equal(int32(1), fixture.bindCalls.Load(), "disable must not reconcile the Portal set")
	s.Equal(hotkeysettings.ResultDisabled, actual.Targets[0].State)
	s.Equal(hotkeysettings.ResultUnconfirmed, actual.Targets[1].State)
	s.Require().NoError(fixture.conn.Emit(fixtureSession, portalClosed, map[string]dbus.Variant{}))
	actual = controller.Observe(ctx, s.event(ctx, backend))
	s.Equal("closed_by_policy", actual.ConnectionStatus)
	s.Equal("portal_session_closed", actual.SessionStatus)
	for actual.Targets[1].State != hotkeysettings.ResultRevoked {
		actual = controller.Observe(ctx, s.event(ctx, backend))
	}
	s.Equal(hotkeysettings.ResultRevoked, actual.Targets[1].State)
	saved, err := values.Read()
	s.Require().NoError(err)
	var assignments []hotkeysettings.Assignment
	s.Require().NoError(json.Unmarshal(saved[hotkeysettings.AssignmentsKey], &assignments))
	s.Require().Len(assignments, 2)
	s.False(assignments[0].Enabled)
	s.Empty(assignments[0].RetryReason, "late revocation must not change disabled intent")
	s.Equal(string(hotkeysettings.ResultRevoked), assignments[1].RetryReason)
}

func (s *portalControllerSuite) TestOpaqueRegistrationCannotApplyOrReplaceSavedIntent() {
	fixture := newPortalFixture(s.T(), 2)
	old := portalAssignment("toggle", "", "")
	fixture.shortcuts = []shortcut{{
		ID: old.ID, Properties: map[string]dbus.Variant{"trigger_description": dbus.MakeVariant("System choice")},
	}}
	values := portalValues(s.T(), []hotkeysettings.Assignment{old})
	ctx, cancel := context.WithTimeout(s.T().Context(), 3*time.Second)
	defer cancel()
	backend, err := New(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = backend.Close() })
	controller := hotkeysettings.NewController(backend, values)
	s.T().Cleanup(controller.Close)
	startup := controller.Run(ctx, hotkeysettings.UICommand{Action: "startup", Hidden: true})
	s.False(startup.Pending)
	savedBefore, err := values.Read()
	s.Require().NoError(err)
	oldBytes := append(json.RawMessage(nil), savedBefore[hotkeysettings.AssignmentsKey]...)
	controller.Run(ctx, hotkeysettings.UICommand{Action: "candidate", Combination: waylandhotkey.Combination{
		Keysym: 'q', Modifiers: waylandhotkey.Super,
	}})
	controller.Run(ctx, hotkeysettings.UICommand{Action: "apply"})
	actual := s.complete(ctx, controller)
	s.False(actual.Completed)
	s.Equal(string(hotkeysettings.ResultUnconfirmed), actual.CandidateStatus)
	s.Equal(hotkeysettings.ResultUnconfirmed, actual.Targets[0].State)
	s.Equal(hotkeysettings.ResultRegistered, actual.Targets[0].Registration)
	savedAfter, err := values.Read()
	s.Require().NoError(err)
	s.Equal(oldBytes, savedAfter[hotkeysettings.AssignmentsKey], "unconfirmed apply must retain old durable intent")
	pressed := 0
	controller.SetDispatcher(func(_ hotkeysettings.Assignment, _ hotkeysettings.ActivationContext, _ func() bool) {
		pressed++
	})
	s.Require().NoError(fixture.emit("Activated", fixtureSession, old.ID, uint64(41), map[string]dbus.Variant{}))
	activation := s.event(ctx, backend)
	controller.Observe(ctx, activation)
	s.Zero(pressed, "unconfirmed replacement must not dispatch")
	s.Require().NoError(fixture.emit("ShortcutsChanged", fixtureSession, []shortcut{{
		ID: old.ID, Properties: map[string]dbus.Variant{"trigger_description": dbus.MakeVariant("Later system choice")},
	}}))
	actual = controller.Observe(ctx, s.event(ctx, backend))
	s.Equal(hotkeysettings.ResultUnconfirmed, actual.Targets[0].State,
		"later opaque evidence must not elevate the assignment to active")
	controller.Observe(ctx, activation)
	s.Zero(pressed, "stale activation remains ignored after opaque change")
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
