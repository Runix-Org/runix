package appearanceview

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/suite"
	"runix/internal/appearance"
)

type portalSchemeSuite struct{ suite.Suite }

func TestPortalSchemeSuite(t *testing.T) { suite.Run(t, new(portalSchemeSuite)) }

func (s *portalSchemeSuite) TestInitialReadChangesAndPortalRestart() {
	command := exec.CommandContext(s.T().Context(), "dbus-daemon", "--session", "--nofork", "--print-address=1")
	stdout, err := command.StdoutPipe()
	s.Require().NoError(err)
	s.Require().NoError(command.Start())
	s.T().Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	address, err := bufio.NewReader(stdout).ReadString('\n')
	s.Require().NoError(err)
	s.T().Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	service, err := dbus.ConnectSessionBus()
	s.Require().NoError(err)
	defer service.Close()
	var value atomic.Uint32
	value.Store(2)
	s.Require().NoError(service.ExportMethodTable(map[string]any{
		"Read": func(namespace, key string) (dbus.Variant, *dbus.Error) {
			if namespace != appearanceNamespace || key != colorSchemeKey {
				return dbus.Variant{}, dbus.NewError("org.freedesktop.portal.Error.NotFound", []any{"Unknown setting"})
			}
			return dbus.MakeVariant(dbus.MakeVariant(value.Load())), nil
		},
	}, settingsPath, settingsInterface))
	owner, err := service.RequestName(settingsService, dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)
	s.Require().Equal(dbus.RequestNameReplyPrimaryOwner, owner)
	updates := make(chan appearance.Scheme, 16)
	ctx, cancel := context.WithCancel(s.T().Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchPortalScheme(ctx, func(scheme appearance.Scheme) { updates <- scheme })
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			s.Fail("portal observer did not stop after cancellation")
		}
	}()
	s.nextScheme(updates, appearance.LightScheme)
	// Signals from a connection that does not own the portal name must not affect appearance.
	foreign, err := dbus.ConnectSessionBus()
	s.Require().NoError(err)
	defer foreign.Close()
	s.Require().NoError(foreign.Emit(settingsPath, settingsInterface+".SettingChanged",
		appearanceNamespace, colorSchemeKey, dbus.MakeVariant(uint32(2))))
	for _, next := range []struct {
		value uint32
		want  appearance.Scheme
	}{
		{1, appearance.DarkScheme},
		{2, appearance.LightScheme},
		{0, appearance.UnknownScheme},
		{99, appearance.UnknownScheme},
	} {
		value.Store(next.value)
		s.Require().NoError(service.Emit(settingsPath, settingsInterface+".SettingChanged",
			appearanceNamespace, colorSchemeKey, dbus.MakeVariant(next.value)))
		s.nextScheme(updates, next.want)
	}
	s.Require().NoError(service.Emit(settingsPath, settingsInterface+".SettingChanged",
		appearanceNamespace, colorSchemeKey, dbus.MakeVariant("dark")))
	s.nextScheme(updates, appearance.UnknownScheme)
	_, err = service.ReleaseName(settingsService)
	s.Require().NoError(err)
	s.nextScheme(updates, appearance.UnknownScheme)
	value.Store(2)
	owner, err = service.RequestName(settingsService, dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)
	s.Require().Equal(dbus.RequestNameReplyPrimaryOwner, owner)
	s.nextScheme(updates, appearance.LightScheme)
}

func (s *portalSchemeSuite) nextScheme(updates <-chan appearance.Scheme, want appearance.Scheme) {
	s.T().Helper()
	select {
	case got := <-updates:
		s.Equal(want, got)
	case <-time.After(3 * time.Second):
		s.FailNow("portal scheme was not delivered", "wanted %s", want)
	}
}
