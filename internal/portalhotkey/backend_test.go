package portalhotkey

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/suite"
	"runix/internal/hotkeysettings"
	"runix/internal/waylandhotkey"
)

type backendSuite struct {
	suite.Suite
	conn    *backendConnection
	backend *Backend
}

type backendConnection struct {
	mu              sync.Mutex
	version         uint32
	created         int
	closed          []dbus.ObjectPath
	attempts        [][]shortcut
	lists           [][]shortcut
	bound           []shortcut
	bindParent      string
	configureParent string
	activationToken string
	eventCh         chan *dbus.Signal
	closeOnce       sync.Once
	bindEntered     chan struct{}
	bindGate        chan struct{}
	configureErr    error
	bindErr         error
}

func newBackendConnection(version uint32) *backendConnection {
	return &backendConnection{version: version, eventCh: make(chan *dbus.Signal, 32)}
}
func (c *backendConnection) apiVersion() uint32 { return c.version }
func (c *backendConnection) createSession(context.Context) (dbus.ObjectPath, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.created++
	return dbus.ObjectPath("/org/freedesktop/portal/desktop/session/runix/s" + strconv.Itoa(c.created)), nil
}

func (c *backendConnection) bind(ctx context.Context, _ dbus.ObjectPath,
	shortcuts []shortcut, parent string,
) ([]shortcut, error) {
	c.mu.Lock()
	c.bindParent = parent
	c.attempts = append(c.attempts, append([]shortcut(nil), shortcuts...))
	entered, gate, bindErr := c.bindEntered, c.bindGate, c.bindErr
	c.mu.Unlock()
	if entered != nil {
		select {
		case <-entered:
		default:
			close(entered)
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if bindErr != nil {
		return nil, bindErr
	}
	return append([]shortcut(nil), c.bound...), nil
}

func (c *backendConnection) list(context.Context, dbus.ObjectPath) ([]shortcut, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := len(c.attempts)
	if index >= len(c.lists) {
		return nil, nil
	}
	return append([]shortcut(nil), c.lists[index]...), nil
}

func (c *backendConnection) configure(_ context.Context, _ dbus.ObjectPath, parent, token string) error {
	c.mu.Lock()
	c.configureParent, c.activationToken = parent, token
	c.mu.Unlock()
	return c.configureErr
}

func (c *backendConnection) closeSession(path dbus.ObjectPath) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = append(c.closed, path)
	return nil
}
func (c *backendConnection) events() <-chan *dbus.Signal { return c.eventCh }
func (c *backendConnection) Close() error                { c.closeOnce.Do(func() { close(c.eventCh) }); return nil }

func (s *backendSuite) SetupTest() {
	s.conn = newBackendConnection(2)
	var err error
	s.backend, err = newBackend(context.Background(), s.conn)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = s.backend.Close() })
}

func (s *backendSuite) TestInitialHistoricalListDoesNotRegisterAndBindSubsetWins() {
	a := portalAssignment("toggle", "", "")
	b := portalAssignment("command", "runix", "settings")
	first := s.backend.session
	s.conn.lists = [][]shortcut{
		{{ID: a.ID}},
		{
			{ID: a.ID, Properties: map[string]dbus.Variant{"trigger_description": dbus.MakeVariant("Ctrl+A")}},
			{ID: b.ID},
		},
	}
	s.conn.bound = []shortcut{{ID: a.ID}}
	results, err := s.backend.Reconcile(context.Background(), []hotkeysettings.Assignment{a, b})
	s.Require().NoError(err)
	s.Equal(first, s.backend.session, "the constructor's initial session is used")
	s.Require().Len(s.conn.attempts, 1)
	s.Require().Len(s.conn.attempts[0], 2)
	s.Require().Len(results, 1)
	s.Equal(a.ID, results[0].ID)
	s.Equal(hotkeysettings.ResultRegistered, results[0].Status)
	s.Equal("Ctrl+A", results[0].Description)
}

func (s *backendSuite) TestDisabledAndGatedPreferencesAreNotBound() {
	disabled := portalAssignment("toggle", "", "")
	disabled.Enabled = false
	gated := portalAssignment("command", "runix", "settings")
	gated.RetryReason = string(hotkeysettings.ResultCancelled)
	results, err := s.backend.Reconcile(context.Background(), []hotkeysettings.Assignment{disabled, gated})
	s.Require().NoError(err)
	s.Empty(results)
	s.Empty(s.conn.attempts)
}

func (s *backendSuite) TestInvalidPreparePreservesExistingSessionOwnership() {
	a := portalAssignment("toggle", "", "")
	s.conn.bound = []shortcut{{ID: a.ID}}
	results, err := s.backend.Reconcile(context.Background(), []hotkeysettings.Assignment{a})
	s.Require().NoError(err)
	s.Require().Len(results, 1)
	oldSession, generation := s.backend.session, results[0].Generation
	invalid := a
	invalid.ID = "unstable"
	_, err = s.backend.Reconcile(context.Background(), []hotkeysettings.Assignment{invalid})
	s.Error(err)
	s.Equal(oldSession, s.backend.session)
	s.Equal(generation, s.backend.owned[a.ID])
}

func (s *backendSuite) TestSubsetChangedAndImmediateDisableGuard() {
	a := portalAssignment("toggle", "", "")
	b := portalAssignment("command", "runix", "settings")
	s.conn.bound = []shortcut{{ID: a.ID}, {ID: b.ID}}
	results, err := s.backend.Reconcile(context.Background(), []hotkeysettings.Assignment{a, b})
	s.Require().NoError(err)
	s.Require().Len(results, 2)
	generation := results[0].Generation
	changed := &dbus.Signal{Name: shortcutsInterface + ".ShortcutsChanged", Path: desktopPath, Body: []any{
		s.backend.session, []shortcut{{
			ID: a.ID, Properties: map[string]dbus.Variant{"trigger_description": dbus.MakeVariant("external")},
		}},
	}}
	s.backend.handleSignal(changed)
	event := <-s.backend.Events()
	s.Equal("changed", event.Kind)
	s.Require().Len(event.Results, 1)
	s.Equal(a.ID, event.Results[0].ID)
	s.Equal("external", event.Results[0].Description)
	_, err = s.backend.Reconcile(context.Background(), []hotkeysettings.Assignment{b})
	s.Require().NoError(err)
	_, valid := s.backend.current(s.backend.session, a.ID)
	s.False(valid)
	_, valid = s.backend.current(s.backend.session, b.ID)
	s.True(valid)
	s.NotEqual(generation, s.backend.owned[b.ID])
}

func (s *backendSuite) TestSessionClosureAndOwnerLossAreDistinct() {
	a := portalAssignment("toggle", "", "")
	s.conn.bound = []shortcut{{ID: a.ID}}
	results, err := s.backend.Reconcile(context.Background(), []hotkeysettings.Assignment{a})
	s.Require().NoError(err)
	s.backend.handleSignal(&dbus.Signal{
		Name: portalClosed, Path: s.backend.session, Body: []any{map[string]dbus.Variant{}},
	})
	closed := <-s.backend.Events()
	s.Equal("session_closed", closed.Kind)
	s.Equal("portal_session_closed", closed.Code)
	revoked := <-s.backend.Events()
	s.Equal("revoked", revoked.Kind)
	s.Equal(results[0].Generation, revoked.Generation)
	s.backend.handleSignal(&dbus.Signal{
		Name: "org.freedesktop.DBus.NameOwnerChanged", Body: []any{desktopService, ":1.20", ""},
	})
	unavailable := <-s.backend.Events()
	s.Equal("available", unavailable.Kind)
	s.Equal("portal_lost", unavailable.Code)
	s.False(unavailable.Available)
}

func (s *backendSuite) TestDialogContextReachesPortalBindAndConfigure() {
	a := portalAssignment("toggle", "", "")
	ctx := hotkeysettings.WithDialogContext(context.Background(), hotkeysettings.DialogContext{
		ParentWindow: "parent-window", ActivationToken: "activation-token",
	})
	_, err := s.backend.Reconcile(ctx, []hotkeysettings.Assignment{a})
	s.Require().NoError(err)
	s.Equal("parent-window", s.conn.bindParent)
	s.NoError(s.backend.Configure(ctx))
	s.Equal("parent-window", s.conn.configureParent)
	s.Equal("activation-token", s.conn.activationToken)
}

func (s *backendSuite) TestConfigureRequiresV2AndUsesDirectCall() {
	s.NoError(s.backend.Configure(context.Background()))
	s.backend.version = 1
	err := s.backend.Configure(context.Background())
	var operation *hotkeysettings.OperationError
	s.True(errors.As(err, &operation))
	s.Equal(hotkeysettings.ResultUnsupported, operation.Result)
}

func (s *backendSuite) TestReconcileCancellationInterruptsPortalBind() {
	a := portalAssignment("toggle", "", "")
	s.conn.bindEntered = make(chan struct{})
	s.conn.bindGate = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := s.backend.Reconcile(ctx, []hotkeysettings.Assignment{a}); result <- err }()
	<-s.conn.bindEntered
	cancel()
	s.ErrorIs(<-result, context.Canceled)
}

func (s *backendSuite) TestNewerSetCancelsDialogAndDoesNotBindObsoleteIDsAgain() {
	a := portalAssignment("toggle", "", "")
	b := portalAssignment("command", "runix", "settings")
	s.conn.bound = []shortcut{{ID: a.ID}, {ID: b.ID}}
	s.conn.bindEntered = make(chan struct{})
	s.conn.bindGate = make(chan struct{})
	ctx, cancel := context.WithTimeout(s.T().Context(), 2*time.Second)
	defer cancel()
	first, latest := make(chan error, 1), make(chan error, 1)
	go func() { _, err := s.backend.Reconcile(ctx, []hotkeysettings.Assignment{a, b}); first <- err }()
	select {
	case <-s.conn.bindEntered:
	case <-ctx.Done():
		s.FailNow("first dialog did not open")
	}
	go func() { _, err := s.backend.Reconcile(ctx, []hotkeysettings.Assignment{b}); latest <- err }()
	select {
	case err := <-first:
		s.ErrorIs(err, context.Canceled)
	case <-ctx.Done():
		s.FailNow("old dialog not cancelled")
	}
	close(s.conn.bindGate)
	select {
	case err := <-latest:
		s.NoError(err)
	case <-ctx.Done():
		s.FailNow("latest set not registered")
	}
	_, active := s.backend.current(s.backend.session, a.ID)
	s.False(active)
	_, active = s.backend.current(s.backend.session, b.ID)
	s.True(active)
	s.Require().Len(s.conn.attempts, 2)
	s.Require().Len(s.conn.attempts[1], 1)
	s.Equal(b.ID, s.conn.attempts[1][0].ID)
}

func (s *backendSuite) TestPolicyClosureDuringSetupIsNotServiceLoss() {
	a := portalAssignment("toggle", "", "")
	s.conn.bindEntered, s.conn.bindGate = make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(s.T().Context(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := s.backend.Reconcile(ctx, []hotkeysettings.Assignment{a}); result <- err }()
	select {
	case <-s.conn.bindEntered:
	case <-ctx.Done():
		s.FailNow("dialog did not open")
	}
	s.backend.handleSignal(&dbus.Signal{
		Name: portalClosed, Path: s.backend.session,
		Body: []any{map[string]dbus.Variant{}},
	})
	select {
	case err := <-result:
		var operation *hotkeysettings.OperationError
		s.Require().ErrorAs(err, &operation)
		s.Equal(hotkeysettings.ResultRevoked, operation.Result)
		s.True(operation.Interactive)
	case <-ctx.Done():
		s.FailNow("policy closure did not end the dialog")
	}
	s.False(s.backend.unavailable)
	closed := <-s.backend.Events()
	s.Equal("session_closed", closed.Kind)
	s.Equal("portal_session_closed", closed.Code)
	s.Empty(s.backend.Events(), "policy closure does not request capability fallback")
}

func (s *backendSuite) TestCloseInterruptsPendingDialog() {
	a := portalAssignment("toggle", "", "")
	s.conn.bindEntered, s.conn.bindGate = make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithTimeout(s.T().Context(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := s.backend.Reconcile(ctx, []hotkeysettings.Assignment{a}); result <- err }()
	select {
	case <-s.conn.bindEntered:
	case <-ctx.Done():
		s.FailNow("dialog did not open")
	}
	s.NoError(s.backend.Close())
	select {
	case err := <-result:
		s.Error(err)
	case <-ctx.Done():
		s.FailNow("shutdown left a dialog pending")
	}
}

func (s *backendSuite) TestActivationCarriesExactSessionGenerationAndReleaseContext() {
	a := portalAssignment("toggle", "", "")
	s.conn.bound = []shortcut{{
		ID: a.ID, Properties: map[string]dbus.Variant{"description": dbus.MakeVariant("Action name")},
	}}
	results, err := s.backend.Reconcile(s.T().Context(), []hotkeysettings.Assignment{a})
	s.Require().NoError(err)
	s.Require().Len(results, 1)
	s.Empty(results[0].Description, "an action label is not a trigger description")
	s.Nil(results[0].Effective)
	for _, member := range []string{"Activated", "Deactivated"} {
		signal := &dbus.Signal{Name: shortcutsInterface + "." + member, Path: desktopPath, Body: []any{
			s.backend.session, a.ID, uint64(42),
			map[string]dbus.Variant{"activation_token": dbus.MakeVariant("transient")},
		}}
		s.backend.handleSignal(signal)
		event := <-s.backend.Events()
		s.Equal(results[0].Generation, event.Generation)
		s.Equal(a.ID, event.BindingID)
		s.Equal(uint64(42), event.Timestamp)
		s.Equal("transient", event.Context.Opaque)
		if member == "Activated" {
			s.Equal("pressed", event.Phase)
		} else {
			s.Equal("released", event.Phase)
		}
		signal.Body[0] = dbus.ObjectPath(sessionPrefix + "retired")
		s.backend.handleSignal(signal)
		s.Empty(s.backend.Events())
	}
}

func portalAssignment(action, provider, item string) hotkeysettings.Assignment {
	assignment := hotkeysettings.Assignment{
		Action: action, ProviderID: provider, ItemID: item, Enabled: true, Activation: "press",
	}
	assignment.ID = assignment.BindingID()
	trigger := waylandhotkey.Trigger{
		Kind:     waylandhotkey.TriggerKeyboard,
		Keyboard: waylandhotkey.Combination{Keysym: 'a', Modifiers: waylandhotkey.Super},
	}
	assignment.Preferred = &trigger
	return assignment
}

func TestBackendSuite(t *testing.T) { suite.Run(t, new(backendSuite)) }
