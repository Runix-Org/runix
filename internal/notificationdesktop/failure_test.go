package notificationdesktop

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/suite"
	"runix/internal/notifications"
)

type failureSuite struct{ suite.Suite }

func TestFailureSuite(t *testing.T) { suite.Run(t, new(failureSuite)) }

func (s *failureSuite) TestAuthenticationCancellationClosesUnresponsiveSocket() {
	dir, err := os.MkdirTemp("", "rx-auth-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(dir)) })
	path := filepath.Join(dir, "bus")
	listener, err := (&net.ListenConfig{}).Listen(s.T().Context(), "unix", path)
	s.Require().NoError(err)
	defer listener.Close()
	s.T().Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+path)
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			accepted <- conn
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	conn, err := connect(ctx)
	s.Error(err)
	s.Nil(conn)
	select {
	case raw := <-accepted:
		defer raw.Close()
		s.Require().NoError(raw.SetReadDeadline(time.Now().Add(time.Second)))
		buffer := make([]byte, 256)
		for {
			_, readErr := raw.Read(buffer)
			if readErr != nil {
				s.ErrorIs(readErr, io.EOF, "canceled authentication must close the socket")
				break
			}
		}
	case <-time.After(time.Second):
		s.Fail("authentication did not reach the private listener")
	}
}

func (s *failureSuite) TestMalformedCapabilitiesRetainsEventAndLaterPublicationRecovers() {
	bus := startPrivateBus(s.T(), []string{"actions"})
	called := make(chan struct{}, 1)
	s.Require().NoError(bus.conn.ExportMethodTable(map[string]interface{}{
		"GetCapabilities": func() (uint32, *dbus.Error) {
			called <- struct{}{}
			return 1, nil
		},
		"Notify": bus.daemon.Notify,
	}, objectPath, iface))
	service := newHiddenService(s.T())
	adapter := Start(service)
	defer adapter.Stop()
	id, ok := service.Create(notifications.Message{Severity: notifications.Error, Source: "fixture", Group: "save"})
	s.Require().True(ok)
	select {
	case <-called:
	case <-time.After(time.Second):
		s.FailNow("malformed capability request was not observed")
	}
	s.Require().NoError(bus.conn.Export(bus.daemon, objectPath, iface))
	repeated, ok := service.Create(notifications.Message{
		Severity: notifications.Error, Source: "fixture", Group: "save", Title: "Try again",
	})
	s.Require().True(ok)
	s.Equal(id, repeated)
	waitFor(s.T(), func() bool { return len(bus.daemon.snapshot()) == 1 })
	s.Equal("Try again", bus.daemon.snapshot()[0].title)
	entry, available := service.Get(id)
	s.Require().True(available)
	s.False(entry.Read)
	s.Equal(uint64(2), entry.Count)
	s.Len(service.Query(notifications.Filter{}), 1)
}

func (s *failureSuite) TestNotifyTimeoutDoesNotBlockNewEventsOrAuthorizeLateReply() {
	bus := startPrivateBus(s.T(), []string{"actions"})
	block := make(chan struct{})
	defer close(block)
	bus.daemon.mu.Lock()
	bus.daemon.block = block
	bus.daemon.mu.Unlock()
	service := newHiddenService(s.T())
	adapter := Start(service)
	defer adapter.Stop()
	_, ok := service.Create(notifications.Message{Severity: notifications.Warning, Title: "Timed out"})
	s.Require().True(ok)
	waitFor(s.T(), func() bool { return len(bus.daemon.snapshot()) == 1 })
	bus.daemon.mu.Lock()
	bus.daemon.block = nil
	bus.daemon.mu.Unlock()
	second, ok := service.Create(notifications.Message{Severity: notifications.Error, Title: "New failure"})
	s.Require().True(ok)
	waitFor(s.T(), func() bool { return len(bus.daemon.snapshot()) == 2 })
	emitAction(s.T(), bus, 1, "default")
	emitAction(s.T(), bus, 2, "default")
	select {
	case action := <-adapter.Actions():
		s.Equal(second, action.ID, "a timed-out Notify reply must not authorize an action")
	case <-time.After(time.Second):
		s.Fail("live delivery did not authorize Details")
	}
	s.Len(service.Query(notifications.Filter{Unread: true}), 2)
}

func (s *failureSuite) TestNotifyErrorDoesNotCreateRecursiveHistory() {
	bus := startPrivateBus(s.T(), []string{"actions"})
	called := make(chan struct{}, 1)
	s.Require().NoError(bus.conn.ExportMethodTable(map[string]interface{}{
		"GetCapabilities": bus.daemon.GetCapabilities,
		"Notify": func(string, uint32, string, string, string, []string, map[string]dbus.Variant, int32) (
			uint32, *dbus.Error,
		) {
			called <- struct{}{}
			return 0, dbus.NewError("org.freedesktop.DBus.Error.Failed", []interface{}{"fixture failure"})
		},
	}, objectPath, iface))
	service := newHiddenService(s.T())
	adapter := Start(service)
	s.T().Cleanup(adapter.Stop)
	_, ok := service.Create(notifications.Message{Severity: notifications.Error, Title: "Retained failure"})
	s.Require().True(ok)
	select {
	case <-called:
	case <-time.After(time.Second):
		s.FailNow("Notify error fixture was not reached")
	}
	adapter.Stop()
	entries := service.Query(notifications.Filter{Unread: true})
	s.Require().Len(entries, 1)
	s.Equal("Retained failure", entries[0].Title)
}
