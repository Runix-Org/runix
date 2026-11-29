package networksettings

import (
	"context"
	"errors"

	"github.com/godbus/dbus/v5"
)

const (
	secretBus         = "org.freedesktop.secrets"
	servicePath       = dbus.ObjectPath("/org/freedesktop/secrets")
	serviceIface      = "org.freedesktop.Secret.Service"
	defaultCollection = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
)

type secretStore interface {
	Probe(context.Context) (available, locked bool, err error)
	Get(context.Context, string) (string, bool, error)
	Put(context.Context, string, string, string, string) error
	Delete(context.Context, string) error
}
type (
	dbusSecrets struct{}
	secretValue struct {
		Session     dbus.ObjectPath
		Parameters  []byte
		Value       []byte
		ContentType string
	}
)

func (dbusSecrets) with(ctx context.Context, fn func(*dbus.Conn) error) error {
	conn, e := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if e != nil {
		return e
	}
	defer conn.Close()
	return fn(conn)
}

func (d dbusSecrets) Probe(ctx context.Context) (bool, bool, error) {
	var available, locked bool
	err := d.with(ctx, func(c *dbus.Conn) error {
		var owner string
		if e := c.BusObject().CallWithContext(ctx,
			"org.freedesktop.DBus.GetNameOwner", 0, secretBus).Store(&owner); e != nil {
			return e
		}
		available = true
		collection := defaultCollection
		if e := c.Object(secretBus, servicePath).CallWithContext(ctx,
			serviceIface+".ReadAlias", dbus.FlagNoAutoStart, "default").Store(&collection); e != nil {
			return e
		}
		if collection == "/" {
			return errors.New("secret service has no default collection")
		}
		var v dbus.Variant
		if e := c.Object(secretBus, collection).CallWithContext(ctx,
			"org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart,
			"org.freedesktop.Secret.Collection", "Locked").Store(&v); e != nil {
			return e
		}
		if e := v.Store(&locked); e != nil {
			return e
		}
		return nil
	})
	return available, locked, err
}

func (d dbusSecrets) Get(ctx context.Context, id string) (string, bool, error) {
	var password string
	var found bool
	err := d.with(ctx, func(c *dbus.Conn) error {
		items, locked, e := searchItems(ctx, c, id)
		if e != nil {
			return e
		}
		if len(locked) > 0 {
			return errors.New("secret service item is locked")
		}
		if len(items) == 0 {
			return nil
		}
		session, e := openSession(ctx, c)
		if e != nil {
			return e
		}
		var sec secretValue
		if e = c.Object(secretBus, items[0]).CallWithContext(ctx,
			"org.freedesktop.Secret.Item.GetSecret", dbus.FlagNoAutoStart, session).Store(&sec); e != nil {
			return e
		}
		password = string(sec.Value)
		found = true
		return nil
	})
	return password, found, err
}

func (d dbusSecrets) Put(ctx context.Context, id, endpoint, user, password string) error {
	return d.with(ctx, func(c *dbus.Conn) error {
		var collection dbus.ObjectPath
		if e := c.Object(secretBus, servicePath).CallWithContext(ctx,
			serviceIface+".ReadAlias", dbus.FlagNoAutoStart, "default").Store(&collection); e != nil {
			return e
		}
		if collection == "/" {
			return errors.New("secret service has no default collection")
		}
		session, e := openSession(ctx, c)
		if e != nil {
			return e
		}
		props := map[string]dbus.Variant{
			"org.freedesktop.Secret.Item.Label": dbus.MakeVariant("runix proxy credentials"),
			"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(map[string]string{
				"application": "runix", "id": id, "endpoint": endpoint, "username": user,
			}),
		}
		sec := secretValue{Session: session, Parameters: []byte{}, Value: []byte(password), ContentType: "text/plain"}
		var item, prompt dbus.ObjectPath
		if e = c.Object(secretBus, collection).CallWithContext(ctx,
			"org.freedesktop.Secret.Collection.CreateItem", dbus.FlagNoAutoStart,
			props, sec, true).Store(&item, &prompt); e != nil {
			return e
		}
		if prompt != "/" {
			return errors.New("secret service requires an interactive prompt")
		}
		return nil
	})
}

func (d dbusSecrets) Delete(ctx context.Context, id string) error {
	return d.with(ctx, func(c *dbus.Conn) error {
		items, locked, e := searchItems(ctx, c, id)
		if e != nil {
			return e
		}
		if len(locked) > 0 {
			return errors.New("secret service item is locked")
		}
		for _, p := range items {
			var prompt dbus.ObjectPath
			if e = c.Object(secretBus, p).CallWithContext(ctx,
				"org.freedesktop.Secret.Item.Delete", dbus.FlagNoAutoStart).Store(&prompt); e != nil {
				return e
			}
			if prompt != "/" {
				return errors.New("secret service requires an interactive prompt")
			}
		}
		return nil
	})
}

func openSession(ctx context.Context, c *dbus.Conn) (dbus.ObjectPath, error) {
	var output dbus.Variant
	var path dbus.ObjectPath
	e := c.Object(secretBus, servicePath).CallWithContext(ctx, serviceIface+".OpenSession",
		dbus.FlagNoAutoStart, "plain", dbus.MakeVariant("")).Store(&output, &path)
	return path, e
}

func searchItems(ctx context.Context, c *dbus.Conn, id string) ([]dbus.ObjectPath, []dbus.ObjectPath, error) {
	if id == "" {
		return nil, nil, errors.New("missing Secret Service reference")
	}
	attrs := map[string]string{"application": "runix", "id": id}
	var unlocked, locked []dbus.ObjectPath
	e := c.Object(secretBus, servicePath).CallWithContext(ctx,
		serviceIface+".SearchItems", dbus.FlagNoAutoStart, attrs).Store(&unlocked, &locked)
	return unlocked, locked, e
}
