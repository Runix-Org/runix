package portalhotkey

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	"runix/internal/hotkeysettings"
)

const fixtureSession = dbus.ObjectPath(sessionPrefix + "runix/test")

type fixtureRequest struct {
	method   string
	path     dbus.ObjectPath
	expected dbus.ObjectPath
}

// Configuration is set before client calls; observations cross channels/atomics.
type portalFixture struct {
	conn                 *dbus.Conn
	version              uint32
	versionValue         any
	responseCode         uint32
	bindResponseCode     uint32
	responseBeforeReturn bool
	returnedPath         dbus.ObjectPath
	sessionHandle        any
	shortcuts            []shortcut
	bindParent           string
	configureParent      string
	configureOptions     map[string]dbus.Variant
	registerError        *dbus.Error
	bindError            *dbus.Error
	requireRegistry      bool
	registered           atomic.Bool
	peersMu              sync.Mutex
	peers                map[dbus.Sender]bool
	configured           atomic.Int32
	bindCalls            atomic.Int32
	listCalls            atomic.Int32
	closedRequests       chan dbus.ObjectPath
	closedSessions       chan dbus.ObjectPath
	requests             chan fixtureRequest
	onRequest            func(fixtureRequest) bool
}

func newPortalFixture(t *testing.T, version uint32) *portalFixture {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Fatal("Portal verification requires dbus-daemon")
	}
	cmd := exec.CommandContext(t.Context(), "dbus-daemon", "--session", "--nofork", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	result, err := conn.RequestName(desktopService, dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.Equal(t, dbus.RequestNameReplyPrimaryOwner, result)
	f := &portalFixture{
		peers: make(map[dbus.Sender]bool),
		conn:  conn, version: version, sessionHandle: string(fixtureSession), requireRegistry: true,
		responseBeforeReturn: true, closedRequests: make(chan dbus.ObjectPath, 16),
		closedSessions: make(chan dbus.ObjectPath, 16), requests: make(chan fixtureRequest, 32),
	}
	require.NoError(t, conn.ExportMethodTable(map[string]any{"Register": f.register}, desktopPath, registryInterface))
	require.NoError(t, conn.ExportMethodTable(
		map[string]any{"Get": f.get}, desktopPath, "org.freedesktop.DBus.Properties"))
	require.NoError(t, conn.ExportMethodTable(map[string]any{
		"CreateSession": f.createSession, "BindShortcuts": f.bindShortcuts,
		"ListShortcuts": f.listShortcuts, "ConfigureShortcuts": f.configureShortcuts,
	}, desktopPath, shortcutsInterface))
	require.NoError(t, conn.ExportMethodTable(map[string]any{
		"Close": func() *dbus.Error { f.closedSessions <- fixtureSession; return nil },
	}, fixtureSession, sessionInterface))
	return f
}

func (f *portalFixture) register(sender dbus.Sender, id string, _ map[string]dbus.Variant) *dbus.Error {
	if f.registerError != nil {
		return f.registerError
	}
	if id != "runix" {
		return dbus.NewError("org.freedesktop.portal.Error.NotAllowed", []any{"Wrong application ID"})
	}
	f.registered.Store(true)
	f.peersMu.Lock()
	f.peers[sender] = true
	f.peersMu.Unlock()
	return nil
}

func (f *portalFixture) get(sender dbus.Sender, iface, property string) (dbus.Variant, *dbus.Error) {
	f.peersMu.Lock()
	registered := f.peers[sender]
	f.peersMu.Unlock()
	if f.requireRegistry && !registered {
		return dbus.Variant{}, dbus.NewError(
			"org.freedesktop.portal.Error.NotAllowed", []any{"Register identity first"})
	}
	if iface != shortcutsInterface || property != "version" {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", nil)
	}
	if f.versionValue != nil {
		return dbus.MakeVariant(f.versionValue), nil
	}
	return dbus.MakeVariant(f.version), nil
}

func (f *portalFixture) response(path dbus.ObjectPath, code uint32, values map[string]dbus.Variant) {
	_ = f.conn.Emit(path, portalResponse, code, values)
}

func (f *portalFixture) submit(method string, sender dbus.Sender, options map[string]dbus.Variant,
	code uint32, values map[string]dbus.Variant,
) (dbus.ObjectPath, *dbus.Error) {
	token, valid := options["handle_token"].Value().(string)
	if !valid {
		return "", dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", nil)
	}
	expected := dbus.ObjectPath(requestPrefix + strings.ReplaceAll(string(sender)[1:], ".", "_") + "/" + token)
	path := expected
	if f.returnedPath != "" {
		path = f.returnedPath
	}
	for _, closePath := range []dbus.ObjectPath{expected, path} {
		endpoint := closePath
		if err := f.conn.ExportMethodTable(map[string]any{
			"Close": func() *dbus.Error { f.closedRequests <- endpoint; return nil },
		}, endpoint, requestInterface); err != nil {
			return "", dbus.MakeFailedError(err)
		}
	}
	request := fixtureRequest{method: method, path: path, expected: expected}
	f.requests <- request
	if f.onRequest != nil && f.onRequest(request) {
		return path, nil
	}
	response := func() { f.response(path, code, values) }
	if f.responseBeforeReturn {
		response()
	} else {
		go response()
	}
	return path, nil
}

func (f *portalFixture) createSession(sender dbus.Sender,
	options map[string]dbus.Variant,
) (dbus.ObjectPath, *dbus.Error) {
	return f.submit("CreateSession", sender, options, f.responseCode,
		map[string]dbus.Variant{"session_handle": dbus.MakeVariant(f.sessionHandle)})
}

func (f *portalFixture) bindShortcuts(sender dbus.Sender, _ dbus.ObjectPath, _ []shortcut,
	parent string, options map[string]dbus.Variant,
) (dbus.ObjectPath, *dbus.Error) {
	f.bindParent = parent
	f.bindCalls.Add(1)
	if f.bindError != nil {
		return "", f.bindError
	}
	return f.submit("BindShortcuts", sender, options, f.bindResponseCode,
		map[string]dbus.Variant{"shortcuts": dbus.MakeVariant(f.shortcuts)})
}

func (f *portalFixture) listShortcuts(sender dbus.Sender, _ dbus.ObjectPath,
	options map[string]dbus.Variant,
) (dbus.ObjectPath, *dbus.Error) {
	f.listCalls.Add(1)
	return f.submit("ListShortcuts", sender, options, 0,
		map[string]dbus.Variant{"shortcuts": dbus.MakeVariant(f.shortcuts)})
}

func (f *portalFixture) configureShortcuts(_ dbus.ObjectPath, parent string,
	options map[string]dbus.Variant,
) *dbus.Error {
	f.configureParent, f.configureOptions = parent, options
	f.configured.Add(1)
	return nil
}

func (f *portalFixture) emit(name string, body ...any) error {
	return f.conn.Emit(desktopPath, shortcutsInterface+"."+name, body...)
}

type transportSuite struct{ suite.Suite }

func TestTransportSuite(t *testing.T) { suite.Run(t, new(transportSuite)) }

func (s *transportSuite) client() context.Context {
	ctx, cancel := context.WithTimeout(s.T().Context(), 2*time.Second)
	s.T().Cleanup(cancel)
	return ctx
}

func (s *transportSuite) TestFastRepliesMatchReturnedPathNotPredictedPath() {
	f := newPortalFixture(s.T(), 2)
	f.returnedPath = requestPrefix + "old_portal/alternate"
	f.onRequest = func(request fixtureRequest) bool {
		// A signal at the prediction must not win when the returned path differs.
		f.response(request.expected, 1, map[string]dbus.Variant{})
		f.response(request.path, 0, map[string]dbus.Variant{"session_handle": dbus.MakeVariant(string(fixtureSession))})
		return true
	}
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	path, err := conn.createSession(ctx)
	s.Require().NoError(err)
	s.Equal(fixtureSession, path)
	s.True(f.registered.Load())
	s.Require().NoError(conn.closeSession(path))
	select {
	case closed := <-f.closedSessions:
		s.Equal(path, closed)
	case <-ctx.Done():
		s.FailNow("session was not closed")
	}
}

func (s *transportSuite) TestCancellationAndFailureAreNotPolicyDenial() {
	for _, code := range []uint32{1, 2} {
		s.Run(strconv.FormatUint(uint64(code), 10), func() {
			f := newPortalFixture(s.T(), 1)
			f.bindResponseCode = code
			ctx := s.client()
			conn, err := newTransport(ctx)
			s.Require().NoError(err)
			s.T().Cleanup(func() { _ = conn.Close() })
			_, err = conn.bind(ctx, fixtureSession, nil, "")
			var operation *hotkeysettings.OperationError
			s.Require().ErrorAs(err, &operation)
			s.True(operation.Interactive)
			if code == 1 {
				s.Equal(hotkeysettings.ResultCancelled, operation.Result)
			} else {
				s.Equal(hotkeysettings.ResultError, operation.Result)
			}
		})
	}
}

func (s *transportSuite) TestBindPassesParentWindowToPortal() {
	f := newPortalFixture(s.T(), 2)
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	_, err = conn.bind(ctx, fixtureSession, nil, "parent-window")
	s.Require().NoError(err)
	s.Equal("parent-window", f.bindParent)
}

func (s *transportSuite) TestOptionalRegistryAndDirectVersionedConfigure() {
	for _, version := range []uint32{1, 2, 9} {
		s.Run(strconv.FormatUint(uint64(version), 10), func() {
			f := newPortalFixture(s.T(), version)
			f.requireRegistry = false
			s.Require().NoError(f.conn.ExportMethodTable(nil, desktopPath, registryInterface))
			ctx := s.client()
			conn, err := newTransport(ctx)
			s.Require().NoError(err)
			s.T().Cleanup(func() { _ = conn.Close() })
			err = conn.configure(ctx, fixtureSession, "parent-window", "activation-token")
			if version == 1 {
				var operation *hotkeysettings.OperationError
				s.Require().ErrorAs(err, &operation)
				s.Equal(hotkeysettings.ResultUnsupported, operation.Result)
				s.Zero(f.configured.Load())
			} else {
				s.NoError(err)
				s.Equal(int32(1), f.configured.Load())
				s.Equal("parent-window", f.configureParent)
				value, ok := f.configureOptions["activation_token"].Value().(string)
				s.True(ok)
				s.Equal("activation-token", value)
			}
		})
	}
}

func (s *transportSuite) TestIdentityDenialDoesNotPretendSupportIsMissing() {
	f := newPortalFixture(s.T(), 2)
	f.registerError = dbus.NewError("org.freedesktop.portal.Error.NotAllowed", []any{"Identity refused"})
	_, err := newTransport(s.client())
	var operation *hotkeysettings.OperationError
	s.Require().ErrorAs(err, &operation)
	s.Equal(hotkeysettings.ResultDenied, operation.Result)
	s.Contains(operation.Message, "identity")
}

func (s *transportSuite) TestInvalidLegacySessionHandleClosesConnection() {
	for _, value := range []any{fixtureSession, "not/a/path", "/"} {
		s.Run(strings.ReplaceAll(dbus.MakeVariant(value).String(), "/", "_"), func() {
			f := newPortalFixture(s.T(), 2)
			f.sessionHandle = value
			ctx := s.client()
			conn, err := newTransport(ctx)
			s.Require().NoError(err)
			s.T().Cleanup(func() { _ = conn.Close() })
			_, err = conn.createSession(ctx)
			s.ErrorContains(err, "session handle")
			select {
			case _, open := <-conn.events():
				s.False(open)
			case <-ctx.Done():
				s.FailNow("connection did not close")
			}
		})
	}
}

func (s *transportSuite) TestCallerCancellationClosesReturnedRequest() {
	f := newPortalFixture(s.T(), 2)
	f.onRequest = func(request fixtureRequest) bool { return request.method == "BindShortcuts" }
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	requestCtx, cancel := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() { _, bindErr := conn.bind(requestCtx, fixtureSession, nil, ""); result <- bindErr }()
	var request fixtureRequest
	select {
	case request = <-f.requests:
	case <-ctx.Done():
		s.FailNow("request not submitted")
	}
	cancel()
	select {
	case err := <-result:
		s.ErrorIs(err, context.Canceled)
	case <-ctx.Done():
		s.FailNow("cancellation blocked")
	}
	select {
	case path := <-f.closedRequests:
		s.Equal(request.path, path)
	case <-ctx.Done():
		s.FailNow("request not closed")
	}
}

func (s *transportSuite) TestOwnerReplacementEndsOutstandingDecision() {
	f := newPortalFixture(s.T(), 2)
	f.onRequest = func(fixtureRequest) bool { return true }
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	result := make(chan error, 1)
	go func() { _, bindErr := conn.bind(ctx, fixtureSession, nil, ""); result <- bindErr }()
	select {
	case <-f.requests:
	case <-ctx.Done():
		s.FailNow("request not submitted")
	}
	_, err = f.conn.ReleaseName(desktopService)
	s.Require().NoError(err)
	replacement, err := dbus.ConnectSessionBus()
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = replacement.Close() })
	_, err = replacement.RequestName(desktopService, dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)
	select {
	case err := <-result:
		var operation *hotkeysettings.OperationError
		s.Require().ErrorAs(err, &operation)
		s.Equal(hotkeysettings.ResultUnavailable, operation.Result)
	case <-ctx.Done():
		s.FailNow("owner loss left a pending decision")
	}
}

func (s *transportSuite) TestMalformedResponseFailsWithoutWaitingForDecisionTimeout() {
	f := newPortalFixture(s.T(), 2)
	f.onRequest = func(request fixtureRequest) bool {
		_ = f.conn.Emit(request.path, portalResponse, "bad", "payload")
		return true
	}
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	_, err = conn.bind(ctx, fixtureSession, nil, "")
	s.Require().Error(err)
	s.False(errors.Is(err, context.DeadlineExceeded))
	s.Contains(err.Error(), "invalid response")
}

func (s *transportSuite) TestCancellationDuringSubmissionClosesPredictedAndAlternateHandles() {
	f := newPortalFixture(s.T(), 2)
	f.returnedPath = requestPrefix + "legacy/late"
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	f.onRequest = func(fixtureRequest) bool { <-release; return true }
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() { _, bindErr := conn.bind(requestCtx, fixtureSession, nil, ""); result <- bindErr }()
	var request fixtureRequest
	select {
	case request = <-f.requests:
	case <-ctx.Done():
		s.FailNow("method was not submitted")
	}
	cancel()
	select {
	case err := <-result:
		s.ErrorIs(err, context.Canceled)
	case <-ctx.Done():
		s.FailNow("cancellation waited for method")
	}
	select {
	case path := <-f.closedRequests:
		s.Equal(request.expected, path)
	case <-ctx.Done():
		s.FailNow("predicted handle not closed")
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case path := <-f.closedRequests:
		s.Equal(request.path, path)
	case <-ctx.Done():
		s.FailNow("late alternate handle not closed")
	}
}

func (s *transportSuite) TestForeignDuplicateAndLateResponsesCannotStealNextRequest() {
	f := newPortalFixture(s.T(), 2)
	foreign, err := dbus.ConnectSessionBus()
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = foreign.Close() })
	var previous dbus.ObjectPath
	f.onRequest = func(request fixtureRequest) bool {
		_ = foreign.Emit(request.path, portalResponse, uint32(1), map[string]dbus.Variant{})
		if previous != "" {
			f.response(previous, 1, map[string]dbus.Variant{})
		}
		f.response(request.path, 0, map[string]dbus.Variant{"shortcuts": dbus.MakeVariant([]shortcut{{ID: "valid"}})})
		f.response(request.path, 1, map[string]dbus.Variant{})
		previous = request.path
		return true
	}
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	for range 2 {
		items, err := conn.bind(ctx, fixtureSession, nil, "")
		s.Require().NoError(err)
		s.Require().Len(items, 1)
		s.Equal("valid", items[0].ID)
	}
}

func (s *transportSuite) TestMalformedAndUnsupportedVersionsRemainDistinct() {
	for _, value := range []any{uint32(0), "2"} {
		s.Run(dbus.MakeVariant(value).String(), func() {
			f := newPortalFixture(s.T(), 2)
			f.versionValue = value
			_, err := newTransport(s.client())
			var operation *hotkeysettings.OperationError
			s.Require().ErrorAs(err, &operation)
			if _, numeric := value.(uint32); numeric {
				s.Equal(hotkeysettings.ResultUnsupported, operation.Result)
			} else {
				s.Equal(hotkeysettings.ResultError, operation.Result)
			}
		})
	}
}

func (s *transportSuite) TestBindingDenialRetainsInteractivePolicyEvidence() {
	f := newPortalFixture(s.T(), 2)
	f.bindError = dbus.NewError("org.freedesktop.portal.Error.NotAllowed", []any{"Policy refused setup"})
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	_, err = conn.bind(ctx, fixtureSession, nil, "")
	var operation *hotkeysettings.OperationError
	s.Require().ErrorAs(err, &operation)
	s.Equal(hotkeysettings.ResultDenied, operation.Result)
	s.True(operation.Interactive)
}

func (s *transportSuite) TestInvalidReturnedRequestPathIsRejectedAndClosed() {
	f := newPortalFixture(s.T(), 2)
	f.returnedPath = "/"
	ctx := s.client()
	conn, err := newTransport(ctx)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = conn.Close() })
	_, err = conn.bind(ctx, fixtureSession, nil, "")
	s.ErrorContains(err, "invalid request path")
	select {
	case path := <-f.closedRequests:
		s.NotEqual(dbus.ObjectPath("/"), path)
	case <-ctx.Done():
		s.FailNow("predicted request not closed after malformed reply")
	}
}
