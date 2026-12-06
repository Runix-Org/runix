package secretstorage

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type secretStorageSuite struct{ suite.Suite }

type fakeSecretService struct {
	mu   sync.Mutex
	item *fakeSecretItem
}
type (
	fakeSecretCollection struct{ service *fakeSecretService }
	fakeSecretItem       struct {
		id      string
		secret  secretValue
		service *fakeSecretService
		locked  atomic.Bool
	}
)

func (f *fakeSecretService) OpenSession(_ string, _ dbus.Variant) (dbus.Variant, dbus.ObjectPath, error) {
	return dbus.MakeVariant(""), dbus.ObjectPath("/session/1"), nil
}

func (f *fakeSecretService) ReadAlias(_ string) (dbus.ObjectPath, error) {
	return defaultCollection, nil
}

func (f *fakeSecretService) SearchItems(attrs map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.item != nil && attrs["id"] == f.item.id {
		if f.item.locked.Load() {
			return nil, []dbus.ObjectPath{dbus.ObjectPath("/item/1")}, nil
		}
		return []dbus.ObjectPath{dbus.ObjectPath("/item/1")}, nil, nil
	}
	return nil, nil, nil
}

func (f *fakeSecretCollection) CreateItem(
	props map[string]dbus.Variant, sec secretValue, _ bool,
) (dbus.ObjectPath, dbus.ObjectPath, error) {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	attrs, ok := props["org.freedesktop.Secret.Item.Attributes"].Value().(map[string]string)
	if !ok {
		return "", "", errors.New("invalid item attributes")
	}
	f.service.item.id = attrs["id"]
	f.service.item.secret = sec
	return dbus.ObjectPath("/item/1"), dbus.ObjectPath("/"), nil
}

func (f *fakeSecretItem) GetSecret(_ dbus.ObjectPath) (secretValue, error) {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	return f.secret, nil
}

func (f *fakeSecretItem) Delete() (dbus.ObjectPath, error) {
	f.service.mu.Lock()
	defer f.service.mu.Unlock()
	f.service.item.id = ""
	return dbus.ObjectPath("/"), nil
}

type fakeProperties struct{ locked atomic.Bool }

func (f *fakeProperties) Get(iface, property string) (dbus.Variant, error) {
	if iface == "org.freedesktop.Secret.Collection" && property == "Locked" {
		return dbus.MakeVariant(f.locked.Load()), nil
	}
	return dbus.Variant{}, errors.New("unknown property")
}

func (s *secretStorageSuite) TestSecretServiceProtocolOnPrivateBus() {
	t := s.T()
	cmd := exec.CommandContext(t.Context(), "dbus-daemon", "--session", "--nofork", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	address, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	defer conn.Close()
	_, err = conn.RequestName(secretBus, dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	fake := &fakeSecretService{item: &fakeSecretItem{}}
	fake.item.service = fake
	collection := &fakeSecretCollection{service: fake}
	require.NoError(t, conn.ExportAll(fake, servicePath, serviceIface))
	require.NoError(t, conn.ExportAll(collection, defaultCollection, "org.freedesktop.Secret.Collection"))
	props := &fakeProperties{}
	require.NoError(t, conn.ExportAll(props, defaultCollection, "org.freedesktop.DBus.Properties"))
	require.NoError(t, conn.ExportAll(fake.item, dbus.ObjectPath("/item/1"), "org.freedesktop.Secret.Item"))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	backend := dbusSecrets{}
	id := "runix-proxy-test-reference"
	require.NoError(t, backend.Put(ctx, id, Record{
		Label:      "runix proxy credentials",
		Attributes: map[string]string{"endpoint": "http://proxy.example:8080", "username": "alice"},
	}, "protocol-test-password"))
	password, found, err := backend.Get(ctx, id)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "protocol-test-password", password)
	available, locked, err := backend.Probe(ctx)
	require.NoError(t, err)
	require.True(t, available)
	require.False(t, locked)
	props.locked.Store(true)
	available, locked, err = backend.Probe(ctx)
	require.NoError(t, err)
	require.True(t, available)
	require.True(t, locked)
	props.locked.Store(false)
	fake.item.locked.Store(true)
	_, _, err = backend.Get(ctx, id)
	require.Error(t, err)
	fake.item.locked.Store(false)
	require.NoError(t, backend.Delete(ctx, id))
	_, found, err = backend.Get(ctx, id)
	require.NoError(t, err)
	require.False(t, found)
}

func TestSecretStorageSuite(t *testing.T) { suite.Run(t, new(secretStorageSuite)) }
