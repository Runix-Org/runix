package portalhotkey

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"runix/internal/hotkeysettings"
)

const (
	callTimeout    = 5 * time.Second
	portalResponse = requestInterface + ".Response"
	portalClosed   = sessionInterface + ".Closed"
	requestPrefix  = "/org/freedesktop/portal/desktop/request/"
	sessionPrefix  = "/org/freedesktop/portal/desktop/session/"
)

type transport struct {
	conn       *dbus.Conn
	owner      string
	uniqueName string
	version    uint32
	eventsCh   chan *dbus.Signal
	done       chan struct{}
	closeOnce  sync.Once
	gate       chan struct{}
	mu         sync.Mutex
	pending    *responseWaiter
}

// Requests are serialized. Early signals are retained only during submission,
// then matched to the actual returned path, not an assumed token suffix.
type responseWaiter struct {
	path     dbus.ObjectPath
	early    map[dbus.ObjectPath]*dbus.Signal
	response chan *dbus.Signal
}

func newTransport(ctx context.Context) (portalConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, portalError("Connect to the session bus", err, false)
	}
	fail := func(err error) (portalConnection, error) { _ = conn.Close(); return nil, err }
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var owner string
	if ownerErr := conn.BusObject().CallWithContext(callCtx,
		"org.freedesktop.DBus.GetNameOwner", 0, desktopService).Store(&owner); ownerErr != nil {
		return fail(portalError("Find the Desktop portal", ownerErr, false))
	}
	// Registry is an optional interface on Desktop, not a second bus service.
	err = conn.Object(owner, desktopPath).CallWithContext(callCtx,
		registryInterface+".Register", 0, "runix", map[string]dbus.Variant{}).Err
	if err != nil && !missingInterface(err) {
		return fail(portalError("Register portal application identity runix", err, false))
	}
	var unique string
	for _, name := range conn.Names() {
		if strings.HasPrefix(name, ":") {
			unique = strings.ReplaceAll(name[1:], ".", "_")
			break
		}
	}
	if unique == "" {
		return fail(errors.New("the session bus did not assign a connection name"))
	}
	t := &transport{
		conn: conn, owner: owner, uniqueName: unique, eventsCh: make(chan *dbus.Signal, 64),
		done: make(chan struct{}), gate: make(chan struct{}, 1),
	}
	t.gate <- struct{}{}
	raw := make(chan *dbus.Signal, 128)
	conn.Signal(raw)
	matches := [][]dbus.MatchOption{
		{dbus.WithMatchSender(owner), dbus.WithMatchInterface(shortcutsInterface)},
		{dbus.WithMatchSender(owner), dbus.WithMatchInterface(requestInterface), dbus.WithMatchMember("Response")},
		{dbus.WithMatchSender(owner), dbus.WithMatchInterface(sessionInterface), dbus.WithMatchMember("Closed")},
		{
			dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, desktopService),
		},
	}
	for _, match := range matches {
		if matchErr := conn.AddMatchSignalContext(callCtx, match...); matchErr != nil {
			return fail(matchErr)
		}
	}
	go t.route(raw)
	var current string
	if ownerErr := conn.BusObject().CallWithContext(callCtx,
		"org.freedesktop.DBus.GetNameOwner", 0, desktopService).Store(&current); ownerErr != nil || current != owner {
		_ = t.Close()
		return nil, unavailableError()
	}
	var value dbus.Variant
	err = conn.Object(owner, desktopPath).CallWithContext(callCtx,
		"org.freedesktop.DBus.Properties.Get", 0, shortcutsInterface, "version").Store(&value)
	if err != nil {
		_ = t.Close()
		return nil, portalError("Read the GlobalShortcuts version", err, false)
	}
	version, ok := value.Value().(uint32)
	if !ok || version == 0 {
		_ = t.Close()
		result := hotkeysettings.ResultError
		if ok {
			result = hotkeysettings.ResultUnsupported
		}
		return nil, &hotkeysettings.OperationError{Result: result, Message: "The GlobalShortcuts version is invalid."}
	}
	t.version = version
	return t, nil
}

func missingInterface(err error) bool {
	var remote dbus.Error
	return errors.As(err, &remote) && (remote.Name == "org.freedesktop.DBus.Error.UnknownMethod" ||
		remote.Name == "org.freedesktop.DBus.Error.UnknownInterface")
}

func unavailableError() error {
	return &hotkeysettings.OperationError{
		Result: hotkeysettings.ResultUnavailable, Message: "The global shortcuts service is unavailable.",
	}
}

func portalError(action string, err error, interactive bool) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	result := hotkeysettings.ResultError
	var remote dbus.Error
	if errors.As(err, &remote) {
		switch remote.Name {
		case "org.freedesktop.DBus.Error.AccessDenied", "org.freedesktop.portal.Error.NotAllowed":
			result = hotkeysettings.ResultDenied
		case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner",
			"org.freedesktop.DBus.Error.Disconnected", "org.freedesktop.DBus.Error.NoReply":
			result = hotkeysettings.ResultUnavailable
		case "org.freedesktop.DBus.Error.UnknownMethod", "org.freedesktop.DBus.Error.UnknownInterface",
			"org.freedesktop.DBus.Error.UnknownProperty":
			result = hotkeysettings.ResultUnsupported
		}
	}
	return &hotkeysettings.OperationError{
		Result: result, Message: action + ": " + err.Error(), Interactive: interactive,
	}
}

func randomToken(prefix string) (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(value[:]), nil
}

func (t *transport) apiVersion() uint32          { return t.version }
func (t *transport) events() <-chan *dbus.Signal { return t.eventsCh }

func (t *transport) Close() error {
	t.closeOnce.Do(func() { close(t.done); _ = t.conn.Close() })
	return nil
}

func (t *transport) route(raw <-chan *dbus.Signal) {
	defer close(t.eventsCh)
	defer func() { _ = t.Close() }()
	for {
		select {
		case <-t.done:
			return
		case <-t.conn.Context().Done():
			return
		case signal, ok := <-raw:
			if !ok {
				return
			}
			if signal == nil {
				continue
			}
			if signal.Name == "org.freedesktop.DBus.NameOwnerChanged" {
				if signal.Sender == "org.freedesktop.DBus" && len(signal.Body) == 3 &&
					signal.Body[0] == desktopService && signal.Body[1] == t.owner && signal.Body[2] != t.owner {
					select {
					case t.eventsCh <- signal:
					default:
					}
					return
				}
				continue
			}
			if signal.Sender != t.owner {
				continue
			}
			if signal.Name == portalResponse {
				t.routeResponse(signal)
				continue
			}
			if signal.Name == portalClosed || signal.Path == desktopPath &&
				strings.HasPrefix(signal.Name, shortcutsInterface+".") {
				select {
				case t.eventsCh <- signal:
				case <-t.done:
					return
				default:
					// Never lose a release/revocation silently or block Response routing.
					return
				}
			}
		}
	}
}

func (t *transport) routeResponse(signal *dbus.Signal) {
	if !validPortalPath(signal.Path, requestPrefix) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	waiter := t.pending
	if waiter == nil {
		return
	}
	if waiter.path == "" {
		if _, exists := waiter.early[signal.Path]; exists {
			return
		}
		if len(waiter.early) == 64 {
			_ = t.Close()
			return
		}
		waiter.early[signal.Path] = signal
	} else if signal.Path == waiter.path {
		select {
		case waiter.response <- signal:
		default:
		}
	}
}

func validPortalPath(path dbus.ObjectPath, prefix string) bool {
	return path.IsValid() && strings.HasPrefix(string(path), prefix) && len(path) > len(prefix)
}

func requestPath(call *dbus.Call) (dbus.ObjectPath, error) {
	if call.Err != nil {
		return "", call.Err
	}
	if len(call.Body) == 1 {
		if path, ok := call.Body[0].(dbus.ObjectPath); ok && validPortalPath(path, requestPrefix) {
			return path, nil
		}
	}
	return "", errors.New("the portal returned an invalid request path")
}

func (t *transport) releaseRequest(waiter *responseWaiter) {
	t.mu.Lock()
	if t.pending == waiter {
		t.pending = nil
	}
	t.mu.Unlock()
	t.gate <- struct{}{}
}

func (t *transport) closeRequest(path dbus.ObjectPath) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	_ = t.conn.Object(t.owner, path).CallWithContext(ctx, requestInterface+".Close", 0).Err
}

func (t *transport) request(ctx context.Context, method string, args ...any) (map[string]dbus.Variant, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.done:
		return nil, unavailableError()
	case <-t.gate:
	}
	waiter := &responseWaiter{early: make(map[dbus.ObjectPath]*dbus.Signal), response: make(chan *dbus.Signal, 1)}
	handedOff := false
	defer func() {
		if !handedOff {
			t.releaseRequest(waiter)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	token, err := randomToken("runix")
	if err != nil {
		return nil, err
	}
	expected := dbus.ObjectPath(requestPrefix + t.uniqueName + "/" + token)
	options := map[string]dbus.Variant{"handle_token": dbus.MakeVariant(token)}
	if len(args) > 0 {
		if supplied, ok := args[len(args)-1].(map[string]dbus.Variant); ok {
			for key, value := range supplied {
				options[key] = value
			}
			args = args[:len(args)-1]
		}
	}
	t.mu.Lock()
	t.pending = waiter
	t.mu.Unlock()
	// Keep the method reply observable after caller cancellation so an old portal's
	// alternate request handle can also be closed. This wait is technically bounded.
	callCtx, cancel := context.WithTimeout(context.Background(), callTimeout)
	call := t.conn.Object(t.owner, desktopPath).GoWithContext(callCtx,
		shortcutsInterface+"."+method, 0, make(chan *dbus.Call, 1), append(args, options)...)
	select {
	case <-ctx.Done():
		handedOff = true
		go func() {
			defer t.releaseRequest(waiter)
			defer cancel()
			t.closeRequest(expected)
			if method == "CreateSession" {
				_ = t.Close()
				return
			}
			select {
			case reply := <-call.Done:
				if path, err := requestPath(reply); err == nil && path != expected {
					t.closeRequest(path)
				}
			case <-t.done:
			}
		}()
		return nil, ctx.Err()
	case <-t.done:
		cancel()
		return nil, unavailableError()
	case reply := <-call.Done:
		cancel()
		path, err := requestPath(reply)
		if err != nil {
			t.closeRequest(expected)
			if method == "CreateSession" {
				_ = t.Close()
			}
			return nil, portalError("Open the portal request", err, method == "BindShortcuts")
		}
		t.mu.Lock()
		waiter.path = path
		if early := waiter.early[path]; early != nil {
			waiter.response <- early
		}
		waiter.early = nil
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			t.closeRequest(path)
			if method == "CreateSession" {
				_ = t.Close()
			}
			return nil, ctx.Err()
		case <-t.done:
			return nil, unavailableError()
		case signal := <-waiter.response:
			if err := ctx.Err(); err != nil {
				t.closeRequest(path)
				if method == "CreateSession" {
					_ = t.Close()
				}
				return nil, err
			}
			var code uint32
			var results map[string]dbus.Variant
			if len(signal.Body) != 2 || dbus.Store(signal.Body, &code, &results) != nil {
				t.closeRequest(path)
				if method == "CreateSession" {
					_ = t.Close()
				}
				return nil, errors.New("the portal returned an invalid response")
			}
			switch code {
			case 0:
				return results, nil
			case 1:
				return nil, &hotkeysettings.OperationError{
					Result:  hotkeysettings.ResultCancelled,
					Message: "Shortcut setup was cancelled.", Interactive: true,
				}
			default:
				return nil, &hotkeysettings.OperationError{
					Result:  hotkeysettings.ResultError,
					Message: fmt.Sprintf("The portal request failed (response %d).", code), Interactive: true,
				}
			}
		}
	}
}

func (t *transport) createSession(ctx context.Context) (dbus.ObjectPath, error) {
	token, err := randomToken("runix_session")
	if err != nil {
		return "", err
	}
	results, err := t.request(ctx, "CreateSession",
		map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(token)})
	if err != nil {
		return "", err
	}
	text, ok := results["session_handle"].Value().(string)
	path := dbus.ObjectPath(text)
	if !ok || !validPortalPath(path, sessionPrefix) {
		_ = t.Close() // A malformed success may have created an unaddressable session.
		return "", errors.New("the portal returned an invalid session handle")
	}
	return path, nil
}

func (t *transport) bind(ctx context.Context, session dbus.ObjectPath,
	shortcuts []shortcut, parent string,
) ([]shortcut, error) {
	results, err := t.request(ctx, "BindShortcuts", session, shortcuts, parent)
	if err != nil {
		return nil, err
	}
	return responseShortcuts(results)
}

func (t *transport) list(ctx context.Context, session dbus.ObjectPath) ([]shortcut, error) {
	results, err := t.request(ctx, "ListShortcuts", session)
	if err != nil {
		return nil, err
	}
	return responseShortcuts(results)
}

func responseShortcuts(results map[string]dbus.Variant) ([]shortcut, error) {
	var items []shortcut
	value, ok := results["shortcuts"]
	if !ok {
		return nil, errors.New("the portal response has no shortcut list")
	}
	if err := value.Store(&items); err != nil {
		return nil, fmt.Errorf("read the portal shortcut list: %w", err)
	}
	return items, nil
}

func (t *transport) configure(ctx context.Context, session dbus.ObjectPath, parent, activationToken string) error {
	if t.version < 2 {
		return &hotkeysettings.OperationError{
			Result:  hotkeysettings.ResultUnsupported,
			Message: "This portal does not support shortcut configuration.",
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	options := map[string]dbus.Variant{}
	if activationToken != "" {
		options["activation_token"] = dbus.MakeVariant(activationToken)
	}
	err := t.conn.Object(t.owner, desktopPath).CallWithContext(callCtx,
		shortcutsInterface+".ConfigureShortcuts", 0, session, parent, options).Err
	if err != nil {
		return portalError("Configure system shortcuts", err, true)
	}
	return nil
}

func (t *transport) closeSession(session dbus.ObjectPath) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	err := t.conn.Object(t.owner, session).CallWithContext(ctx, sessionInterface+".Close", 0).Err
	if err != nil {
		return portalError("Close the shortcut session", err, false)
	}
	return nil
}
