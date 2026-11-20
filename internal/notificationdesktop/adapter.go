// Package notificationdesktop owns optional freedesktop notification delivery.
package notificationdesktop

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"runix/internal/notifications"
)

const (
	busName       = "org.freedesktop.Notifications"
	objectPath    = dbus.ObjectPath("/org/freedesktop/Notifications")
	iface         = "org.freedesktop.Notifications"
	ioTimeout     = 2 * time.Second
	deliveryLimit = 500
)

// Activation is a captured, user-requested Details route, not a callback.
type Activation struct{ ID, Revision uint64 }

// Adapter owns one bus connection and one bounded delivery worker.
type Adapter struct {
	service *notifications.Service
	ctx     context.Context
	cancel  context.CancelFunc
	actions chan Activation
	done    chan struct{}
	once    sync.Once
}

func Start(service *notifications.Service) *Adapter {
	ctx, cancel := context.WithCancel(context.Background())
	a := &Adapter{
		service: service, ctx: ctx, cancel: cancel,
		actions: make(chan Activation, 1), done: make(chan struct{}),
	}
	go func() {
		defer cancel()
		a.run()
	}()
	return a
}

func (a *Adapter) Actions() <-chan Activation { return a.actions }

// Stop cancels I/O and joins before the service and GUI are destroyed.
func (a *Adapter) Stop() {
	a.once.Do(a.cancel)
	<-a.done
}

type delivered struct {
	internal uint64
	revision uint64
	actions  bool
}

type deliveries struct {
	byDaemon   map[uint32]delivered
	byInternal map[uint64]uint32
}

func (d *deliveries) clear() {
	clear(d.byDaemon)
	clear(d.byInternal)
}

func (d *deliveries) remove(id uint32) {
	if entry, exists := d.byDaemon[id]; exists {
		delete(d.byInternal, entry.internal)
		delete(d.byDaemon, id)
	}
}

func (d *deliveries) put(id uint32, value delivered) {
	if previous := d.byInternal[value.internal]; previous != 0 {
		d.remove(previous)
	}
	d.remove(id)
	if len(d.byDaemon) == deliveryLimit {
		// IDs are monotonic within a service session. Evict the oldest metadata,
		// not internal history or the source operation.
		oldest := ^uint64(0)
		for internal := range d.byInternal {
			if internal < oldest {
				oldest = internal
			}
		}
		d.remove(d.byInternal[oldest])
	}
	d.byDaemon[id] = value
	d.byInternal[value.internal] = id
}

func (a *Adapter) run() {
	defer close(a.done)
	defer close(a.actions)
	conn, err := connect(a.ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 32)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	ctx, cancel := context.WithTimeout(a.ctx, ioTimeout)
	err = conn.AddMatchSignalContext(ctx,
		dbus.WithMatchObjectPath(objectPath), dbus.WithMatchInterface(iface))
	if err == nil {
		err = conn.AddMatchSignalContext(ctx,
			dbus.WithMatchSender("org.freedesktop.DBus"),
			dbus.WithMatchObjectPath("/org/freedesktop/DBus"),
			dbus.WithMatchInterface("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, busName))
	}
	cancel()
	if err != nil {
		return
	}
	// Closing this private connection removes both subscriptions without waiting
	// for an unresponsive bus during teardown.
	delivery := deliveries{byDaemon: make(map[uint32]delivered), byInternal: make(map[uint64]uint32)}
	owner := ""
	var caps []string
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-conn.Context().Done():
			return
		case event := <-a.service.DesktopEvents():
			_, valid := a.service.DesktopEntry(event)
			if !valid {
				continue
			}
			current, ownerErr := daemonOwner(a.ctx, conn)
			if ownerErr != nil || current != owner {
				delivery.clear()
				owner, caps = "", nil
			}
			if ownerErr != nil {
				continue
			}
			if owner == "" {
				caps, err = capabilities(a.ctx, conn, current)
				if err != nil {
					continue
				}
				owner = current
			}
			// A grouped event may have changed during capability I/O.
			entry, valid := a.service.DesktopEntry(event)
			if valid {
				a.deliver(conn, owner, caps, entry, &delivery)
			}
		case signal, open := <-signals:
			if !open {
				return
			}
			if signal == nil {
				continue
			}
			if signal.Sender == "org.freedesktop.DBus" &&
				signal.Path == "/org/freedesktop/DBus" &&
				signal.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(signal.Body) == 3 {
				name, nameOK := signal.Body[0].(string)
				_, oldOK := signal.Body[1].(string)
				next, nextOK := signal.Body[2].(string)
				if nameOK && oldOK && nextOK && name == busName && next != owner {
					delivery.clear()
					owner, caps = "", nil
				}
				continue
			}
			if owner == "" || signal.Sender != owner || signal.Path != objectPath || len(signal.Body) != 2 {
				continue
			}
			id, valid := signal.Body[0].(uint32)
			if !valid {
				continue
			}
			switch signal.Name {
			case iface + ".NotificationClosed":
				if _, valid = signal.Body[1].(uint32); valid {
					delivery.remove(id)
				}
			case iface + ".ActionInvoked":
				action, actionOK := signal.Body[1].(string)
				value, exists := delivery.byDaemon[id]
				if !actionOK || action != "default" || !exists || !value.actions {
					continue
				}
				current, ownerErr := daemonOwner(a.ctx, conn)
				if ownerErr != nil || current != owner {
					delivery.clear()
					owner, caps = "", nil
					continue
				}
				entry, available, retained := a.service.Detail(value.internal)
				if !available || !retained || entry.ActionRevision != value.revision ||
					!a.service.ValidateAction(value.internal, value.revision) {
					delivery.remove(id)
					continue
				}
				// One activation per daemon delivery. The GUI validates again.
				delivery.remove(id)
				select {
				case a.actions <- Activation{ID: value.internal, Revision: value.revision}:
				default:
				}
			}
		}
	}
}

// connect supports Linux session-bus Unix addresses (including abstract sockets)
// without autolaunching a daemon. Dial, authentication and Hello share a deadline.
func connect(ctx context.Context) (*dbus.Conn, error) {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" {
		runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
		if runtimeDir == "" {
			return nil, errors.New("session bus is unavailable")
		}
		address = "unix:path=" + url.PathEscape(filepath.Join(runtimeDir, "bus"))
	}
	setup, cancel := context.WithTimeout(ctx, ioTimeout)
	defer cancel()
	var lastErr error
	for _, candidate := range strings.Split(address, ";") {
		name, valid := unixAddress(candidate)
		if !valid {
			continue
		}
		raw, err := (&net.Dialer{}).DialContext(setup, "unix", name)
		if err != nil {
			lastErr = err
			continue
		}
		stop := context.AfterFunc(setup, func() { _ = raw.Close() })
		conn, err := dbus.NewConn(raw, dbus.WithContext(ctx))
		if err == nil {
			err = conn.Auth(nil)
		}
		if err == nil {
			err = conn.Hello()
		}
		stopped := stop()
		if err == nil && stopped && setup.Err() == nil {
			return conn, nil
		}
		if conn != nil {
			_ = conn.Close()
		} else {
			_ = raw.Close()
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("session bus has no supported Unix address")
	}
	return nil, lastErr
}

func unixAddress(address string) (string, bool) {
	fields, unix := strings.CutPrefix(address, "unix:")
	if !unix {
		return "", false
	}
	for _, field := range strings.Split(fields, ",") {
		key, encoded, found := strings.Cut(field, "=")
		if !found || (key != "path" && key != "abstract") {
			continue
		}
		value, err := url.PathUnescape(encoded)
		if err != nil || value == "" || strings.ContainsRune(value, 0) {
			return "", false
		}
		if key == "abstract" {
			value = "\x00" + value
		} else if !filepath.IsAbs(value) {
			return "", false
		}
		return value, true
	}
	return "", false
}

func daemonOwner(ctx context.Context, conn *dbus.Conn) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ioTimeout)
	defer cancel()
	var owner string
	err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, busName).Store(&owner)
	if err == nil && !strings.HasPrefix(owner, ":") {
		err = errors.New("notification daemon returned an invalid owner")
	}
	return owner, err
}

func capabilities(ctx context.Context, conn *dbus.Conn, owner string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, ioTimeout)
	defer cancel()
	var caps []string
	err := conn.Object(owner, objectPath).CallWithContext(ctx, iface+".GetCapabilities", 0).Store(&caps)
	return caps, err
}

func (a *Adapter) deliver(conn *dbus.Conn, owner string, caps []string,
	entry notifications.Entry, delivery *deliveries,
) {
	body := entry.Message
	if slices.Contains(caps, "body-markup") {
		body = html.EscapeString(body)
	}
	var actions []string
	hasActions := slices.Contains(caps, "actions")
	if hasActions && (entry.Persistence != notifications.Ephemeral) {
		actions = []string{"default", "Show Details"}
	}
	urgency := byte(0)
	switch entry.Severity {
	case notifications.Warning:
		urgency = 1
	case notifications.Error:
		urgency = 2
	}
	ctx, cancel := context.WithTimeout(a.ctx, ioTimeout)
	defer cancel()
	var id uint32
	err := conn.Object(owner, objectPath).CallWithContext(ctx, iface+".Notify", 0,
		"runix", delivery.byInternal[entry.ID], "", entry.Title, body, actions,
		map[string]dbus.Variant{"urgency": dbus.MakeVariant(urgency)}, int32(-1)).Store(&id)
	if err != nil {
		if a.ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "Desktop notification delivery failed.")
		}
		return
	}
	if id != 0 {
		delivery.put(id, delivered{internal: entry.ID, revision: entry.ActionRevision, actions: len(actions) != 0})
	}
}
