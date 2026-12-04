// Package portalhotkey implements the public GlobalShortcuts portal backend.
package portalhotkey

import (
	"context"

	"github.com/godbus/dbus/v5"
)

const (
	desktopService                     = "org.freedesktop.portal.Desktop"
	desktopPath        dbus.ObjectPath = "/org/freedesktop/portal/desktop"
	shortcutsInterface                 = "org.freedesktop.portal.GlobalShortcuts"
	requestInterface                   = "org.freedesktop.portal.Request"
	sessionInterface                   = "org.freedesktop.portal.Session"
	registryInterface                  = "org.freedesktop.host.portal.Registry"
)

// shortcut preserves the portal's a(sa{sv}) wire representation. Returned
// descriptions are opaque display text, never locally parsed shortcuts.
type shortcut struct {
	ID         string
	Properties map[string]dbus.Variant
}

// portalConnection is private to this backend. The transport filters signals by
// the captured unique service owner and forwards NameOwnerChanged on owner loss.
// Closing it interrupts requests and closes the dedicated bus connection.
type portalConnection interface {
	apiVersion() uint32
	createSession(context.Context) (dbus.ObjectPath, error)
	bind(context.Context, dbus.ObjectPath, []shortcut, string) ([]shortcut, error)
	list(context.Context, dbus.ObjectPath) ([]shortcut, error)
	configure(context.Context, dbus.ObjectPath, string, string) error
	closeSession(dbus.ObjectPath) error
	events() <-chan *dbus.Signal
	Close() error
}
