package appearanceview

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
	"runix/internal/appearance"
)

const (
	settingsService     = "org.freedesktop.portal.Desktop"
	settingsPath        = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	settingsInterface   = "org.freedesktop.portal.Settings"
	appearanceNamespace = "org.freedesktop.appearance"
	colorSchemeKey      = "color-scheme"
	settingsCallTimeout = 2 * time.Second
)

// watchPortalScheme reports the initial preference, including unavailable/no preference,
// then follows settings changes and portal ownership without polling or starting a service.
func watchPortalScheme(ctx context.Context, update func(appearance.Scheme)) {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		update(appearance.UnknownScheme)
		return
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	matches := [][]dbus.MatchOption{
		{
			dbus.WithMatchSender(settingsService), dbus.WithMatchObjectPath(settingsPath),
			dbus.WithMatchInterface(settingsInterface), dbus.WithMatchMember("SettingChanged"),
			dbus.WithMatchArg(0, appearanceNamespace), dbus.WithMatchArg(1, colorSchemeKey),
		},
		{
			dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchInterface("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, settingsService),
		},
	}
	callCtx, cancel := context.WithTimeout(ctx, settingsCallTimeout)
	for _, match := range matches {
		if err := conn.AddMatchSignalContext(callCtx, match...); err != nil {
			cancel()
			update(appearance.UnknownScheme)
			return
		}
	}
	cancel()
	update(readPortalScheme(ctx, conn))
	for {
		select {
		case <-ctx.Done():
			return
		case <-conn.Context().Done():
			if ctx.Err() == nil {
				update(appearance.UnknownScheme)
			}
			return
		case signal, ok := <-signals:
			if !ok {
				update(appearance.UnknownScheme)
				return
			}
			switch signal.Name {
			case settingsInterface + ".SettingChanged":
				if len(signal.Body) == 3 && signal.Body[0] == appearanceNamespace && signal.Body[1] == colorSchemeKey {
					update(decodePortalScheme(signal.Body[2]))
				}
			case "org.freedesktop.DBus.NameOwnerChanged":
				if len(signal.Body) == 3 && signal.Body[0] == settingsService {
					update(readPortalScheme(ctx, conn))
				}
			}
		}
	}
}

func readPortalScheme(ctx context.Context, conn *dbus.Conn) appearance.Scheme {
	callCtx, cancel := context.WithTimeout(ctx, settingsCallTimeout)
	defer cancel()
	var value dbus.Variant
	// Read is available in both Settings v1 and v2; v1 returns an extra variant layer.
	err := conn.Object(settingsService, settingsPath).CallWithContext(callCtx,
		settingsInterface+".Read", dbus.FlagNoAutoStart, appearanceNamespace, colorSchemeKey).Store(&value)
	if err != nil {
		return appearance.UnknownScheme
	}
	return decodePortalScheme(value)
}

func decodePortalScheme(value any) appearance.Scheme {
	for {
		switch typed := value.(type) {
		case dbus.Variant:
			value = typed.Value()
		case uint32:
			switch typed {
			case 1:
				return appearance.DarkScheme
			case 2:
				return appearance.LightScheme
			default:
				return appearance.UnknownScheme
			}
		default:
			return appearance.UnknownScheme
		}
	}
}
