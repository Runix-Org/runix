package secretstorage

import (
	"bufio"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

type unlockFixtureService struct {
	*fakeSecretService
	missingCollection atomic.Bool
	requested         chan []dbus.ObjectPath
}

func (f *unlockFixtureService) ReadAlias(_ string) (dbus.ObjectPath, error) {
	if f.missingCollection.Load() {
		return dbus.ObjectPath("/"), nil
	}
	return defaultCollection, nil
}

func (f *unlockFixtureService) Unlock(paths []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, error) {
	f.requested <- paths
	return nil, dbus.ObjectPath("/prompt/1"), nil
}

type unlockFixturePrompt struct {
	connection *dbus.Conn
	item       *fakeSecretItem
	properties *fakeProperties
	dismissed  atomic.Bool
	wait       atomic.Bool
	started    chan struct{}
}

func (f *unlockFixturePrompt) Prompt(_ string) error {
	f.started <- struct{}{}
	if f.wait.Load() {
		return nil
	}
	dismissed := f.dismissed.Load()
	if !dismissed {
		f.item.locked.Store(false)
		f.properties.locked.Store(false)
	}
	return f.connection.Emit(dbus.ObjectPath("/prompt/1"), "org.freedesktop.Secret.Prompt.Completed",
		dismissed, dbus.MakeVariant([]dbus.ObjectPath{dbus.ObjectPath("/item/1")}))
}

func (s *secretStorageSuite) privateBus() *dbus.Conn {
	s.T().Helper()
	command := exec.CommandContext(s.T().Context(), "dbus-daemon", "--session", "--nofork", "--print-address=1")
	stdout, err := command.StdoutPipe()
	s.Require().NoError(err)
	s.Require().NoError(command.Start())
	s.T().Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	ready := make(chan string, 1)
	go func() {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr == nil {
			ready <- strings.TrimSpace(line)
		}
		close(ready)
	}()
	var address string
	select {
	case address = <-ready:
		s.Require().NotEmpty(address, "private bus did not print its address")
	case <-time.After(3 * time.Second):
		_ = command.Process.Kill()
		<-ready
		s.FailNow("private bus did not start")
	}
	s.T().Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	connection, err := dbus.Connect(address)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = connection.Close() })
	return connection
}

func (s *secretStorageSuite) privateService() *dbus.Conn {
	s.T().Helper()
	connection := s.privateBus()
	reply, err := connection.RequestName(secretBus, dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)
	s.Require().Equal(dbus.RequestNameReplyPrimaryOwner, reply)
	return connection
}

func (s *secretStorageSuite) unlockFixture() (*unlockFixtureService, *unlockFixturePrompt) {
	s.T().Helper()
	connection := s.privateService()
	base := &fakeSecretService{item: &fakeSecretItem{id: "locked-reference", secret: secretValue{
		Session: dbus.ObjectPath("/session/1"), Value: []byte("private-test-secret"), ContentType: "text/plain",
	}}}
	base.item.service = base
	base.item.locked.Store(true)
	service := &unlockFixtureService{fakeSecretService: base, requested: make(chan []dbus.ObjectPath, 4)}
	properties := &fakeProperties{}
	properties.locked.Store(true)
	prompt := &unlockFixturePrompt{
		connection: connection, item: base.item, properties: properties, started: make(chan struct{}, 4),
	}
	s.Require().NoError(connection.ExportAll(service, servicePath, serviceIface))
	s.Require().NoError(connection.ExportAll(properties, defaultCollection, "org.freedesktop.DBus.Properties"))
	s.Require().NoError(connection.ExportAll(base.item, dbus.ObjectPath("/item/1"), "org.freedesktop.Secret.Item"))
	s.Require().NoError(connection.ExportAll(prompt, dbus.ObjectPath("/prompt/1"), "org.freedesktop.Secret.Prompt"))
	return service, prompt
}

func (s *secretStorageSuite) TestUnlockReadsSecretAfterImmediatePromptCompletion() {
	service, _ := s.unlockFixture()
	ctx, cancel := context.WithTimeout(s.T().Context(), time.Second)
	defer cancel()
	backend := dbusSecrets{}
	_, _, err := backend.Get(ctx, "locked-reference")
	s.ErrorIs(err, ErrLocked)
	s.Require().NoError(backend.UnlockReference(ctx, "locked-reference"))
	select {
	case paths := <-service.requested:
		s.ElementsMatch([]dbus.ObjectPath{defaultCollection, dbus.ObjectPath("/item/1")}, paths)
	default:
		s.FailNow("unlock returned without requesting the locked objects")
	}
	password, found, err := backend.Get(ctx, "locked-reference")
	s.Require().NoError(err)
	s.True(found)
	s.Equal("private-test-secret", password)
}

func (s *secretStorageSuite) TestDismissedPromptKeepsSecretLockedUntilExplicitRetry() {
	_, prompt := s.unlockFixture()
	prompt.dismissed.Store(true)
	ctx, cancel := context.WithTimeout(s.T().Context(), time.Second)
	defer cancel()
	backend := dbusSecrets{}
	s.ErrorIs(backend.UnlockReference(ctx, "locked-reference"), ErrCancelled)
	_, _, err := backend.Get(ctx, "locked-reference")
	s.ErrorIs(err, ErrLocked)
	prompt.dismissed.Store(false)
	s.Require().NoError(backend.UnlockReference(ctx, "locked-reference"))
	password, found, err := backend.Get(ctx, "locked-reference")
	s.Require().NoError(err)
	s.True(found)
	s.Equal("private-test-secret", password)
}

func (s *secretStorageSuite) TestCancelledPromptWaitCanBeRetried() {
	_, prompt := s.unlockFixture()
	prompt.wait.Store(true)
	ctx, cancel := context.WithCancel(s.T().Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- (dbusSecrets{}).UnlockReference(ctx, "locked-reference") }()
	select {
	case <-prompt.started:
	case <-time.After(time.Second):
		s.FailNow("system prompt was not requested")
	}
	cancel()
	select {
	case err := <-finished:
		s.ErrorIs(err, ErrCancelled)
	case <-time.After(time.Second):
		s.FailNow("cancelled prompt did not release its caller")
	}
	prompt.wait.Store(false)
	retry, retryCancel := context.WithTimeout(s.T().Context(), time.Second)
	defer retryCancel()
	s.Require().NoError((dbusSecrets{}).UnlockReference(retry, "locked-reference"))
	password, found, err := (dbusSecrets{}).Get(retry, "locked-reference")
	s.Require().NoError(err)
	s.True(found)
	s.Equal("private-test-secret", password)
}

func (s *secretStorageSuite) TestMissingCollectionIsDiagnosedWithProviderPresent() {
	service, _ := s.unlockFixture()
	service.missingCollection.Store(true)
	available, locked, err := (dbusSecrets{}).Probe(s.T().Context())
	s.True(available)
	s.False(locked)
	s.ErrorIs(err, ErrCollection)
	s.ErrorIs((dbusSecrets{}).Unlock(s.T().Context()), ErrCollection)
}

func (s *secretStorageSuite) TestAbsentProviderAndSessionBusAreUnavailable() {
	_ = s.privateBus()
	available, _, err := (dbusSecrets{}).Probe(s.T().Context())
	s.False(available)
	s.Error(err)
	s.T().Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(s.T().TempDir(), "missing-bus"))
	available, _, err = (dbusSecrets{}).Probe(s.T().Context())
	s.False(available)
	s.Error(err)
}
