package notificationdesktop

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"runix/internal/notifications"

	"github.com/stretchr/testify/suite"
)

type fakeDaemon struct {
	mu    sync.Mutex
	caps  []string
	next  uint32
	calls []fakeCall
	block <-chan struct{}
}
type fakeCall struct {
	id          uint32
	replaces    uint32
	title, body string
	actions     []string
	hints       map[string]dbus.Variant
}

func (f *fakeDaemon) GetCapabilities() ([]string, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.caps...), nil
}

func (f *fakeDaemon) Notify(
	_ string, replaces uint32, _, title, body string,
	actions []string, hints map[string]dbus.Variant, _ int32,
) (uint32, *dbus.Error) {
	f.mu.Lock()
	f.next++
	id := f.next
	f.calls = append(f.calls, fakeCall{id, replaces, title, body, append([]string(nil), actions...), hints})
	block := f.block
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	return id, nil
}

func (f *fakeDaemon) snapshot() []fakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCall(nil), f.calls...)
}

type privateBus struct {
	address string
	cmd     *exec.Cmd
	daemon  *fakeDaemon
	conn    *dbus.Conn
}

func startPrivateBus(t *testing.T, caps []string) *privateBus {
	t.Helper()
	binary, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon unavailable")
	}
	dir, err := os.MkdirTemp("", "rd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "b")
	cmd := exec.CommandContext(t.Context(), binary, "--session", "--nofork", "--nopidfile",
		"--address=unix:path="+socket, "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	b := &privateBus{cmd: cmd, daemon: &fakeDaemon{caps: append([]string(nil), caps...)}}
	scanner := bufio.NewScanner(stdout)
	ready := make(chan bool, 1)
	scanDone := make(chan struct{})
	t.Cleanup(func() {
		b.close()
		<-scanDone
	})
	go func() {
		defer close(scanDone)
		ready <- scanner.Scan()
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatalf("private bus did not print its address: %v", scanner.Err())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("private bus did not start")
	}
	b.address = strings.TrimSpace(scanner.Text())
	if b.address == "" {
		t.Fatal("private bus returned empty address")
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", b.address)
	b.conn, err = dbus.Connect(b.address)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.conn.Export(b.daemon, objectPath, iface); err != nil {
		t.Fatal(err)
	}
	reply, err := b.conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("private notification daemon did not acquire its name: reply=%v, error=%v", reply, err)
	}
	return b
}

func (b *privateBus) close() {
	if b.conn != nil {
		_ = b.conn.Close()
	}
	if b.cmd != nil && b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
		_ = b.cmd.Wait()
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for private D-Bus activity")
}

func newHiddenService(t *testing.T) *notifications.Service {
	t.Helper()
	s := notifications.New()
	s.SetVisible(false)
	t.Cleanup(s.Close)
	return s
}

func emitAction(t *testing.T, b *privateBus, id uint32, action string) {
	t.Helper()
	if err := b.conn.Emit(objectPath, iface+".ActionInvoked", id, action); err != nil {
		t.Fatal(err)
	}
}

func emitClosed(t *testing.T, b *privateBus, id uint32) {
	t.Helper()
	if err := b.conn.Emit(objectPath, iface+".NotificationClosed", id, uint32(2)); err != nil {
		t.Fatal(err)
	}
}

type desktopSuite struct{ suite.Suite }

func TestDesktopSuite(t *testing.T) { suite.Run(t, new(desktopSuite)) }

func (suite *desktopSuite) TestPrivateBusDeliverySafeProjectionAndReplacement() {
	t := suite.T()
	b := startPrivateBus(t, []string{"actions", "body-markup"})
	s := newHiddenService(t)
	a := Start(s)
	t.Cleanup(a.Stop)
	first, ok := s.Create(notifications.Message{
		Source: "test", Group: "same", Severity: notifications.Warning, Title: "<Safe>",
		Message: "hello <script>&", Details: "PRIVATE DETAILS", SessionDetails: "PRIVATE SESSION",
	})
	if !ok {
		t.Fatal("create failed")
	}
	waitFor(t, func() bool { return len(b.daemon.snapshot()) == 1 })
	calls := b.daemon.snapshot()
	call := calls[0]
	if call.title != "<Safe>" || call.body != "hello &lt;script&gt;&amp;" || strings.Contains(call.body, "PRIVATE") {
		t.Fatalf("unsafe notification projection: %#v", call)
	}
	if len(call.actions) != 2 || call.actions[0] != "default" || call.actions[1] != "Show Details" {
		t.Fatalf("unexpected action list: %#v", call.actions)
	}
	if got := call.hints["urgency"].Value(); got != byte(1) {
		t.Fatalf("warning urgency=%v", got)
	}
	second, ok := s.Create(notifications.Message{
		Source: "test", Group: "same", Severity: notifications.Error, Title: "Updated",
		Message: "updated", Details: "PRIVATE", SessionDetails: "PRIVATE",
	})
	if !ok || second != first {
		t.Fatalf("expected one grouped history record: %d %d %v", first, second, ok)
	}
	waitFor(t, func() bool { return len(b.daemon.snapshot()) == 2 })
	calls = b.daemon.snapshot()
	if calls[1].replaces != calls[0].id {
		t.Fatalf("replacement id=%d, first=%d", calls[1].replaces, calls[0].id)
	}
	if got := calls[1].hints["urgency"].Value(); got != byte(2) {
		t.Fatalf("error urgency=%v", got)
	}
	entry, exists := s.Get(first)
	if !exists || entry.Read {
		t.Fatalf("desktop delivery mutated internal record: %#v", entry)
	}
	if got := len(s.Snapshot()); got != 1 {
		t.Fatalf("desktop delivery duplicated history: %d", got)
	}
}

type actionFixture struct {
	bus     *privateBus
	service *notifications.Service
	adapter *Adapter
}

func (suite *desktopSuite) actionFixture() actionFixture {
	t := suite.T()
	t.Helper()
	bus := startPrivateBus(t, []string{"actions"})
	service := newHiddenService(t)
	adapter := Start(service)
	t.Cleanup(adapter.Stop)
	return actionFixture{bus, service, adapter}
}

func (suite *desktopSuite) publish(f actionFixture, message notifications.Message) (notifications.Entry, fakeCall) {
	suite.T().Helper()
	before := len(f.bus.daemon.snapshot())
	id, ok := f.service.Create(message)
	suite.Require().True(ok)
	waitFor(suite.T(), func() bool { return len(f.bus.daemon.snapshot()) == before+1 })
	entry, exists := f.service.Get(id)
	suite.Require().True(exists)
	return entry, f.bus.daemon.snapshot()[before]
}

// A valid signal on the same connection puts an observable boundary after rejected signals.
func (suite *desktopSuite) expectActivation(f actionFixture, entry notifications.Entry, call fakeCall) {
	suite.T().Helper()
	emitAction(suite.T(), f.bus, call.id, "default")
	select {
	case got, open := <-f.adapter.Actions():
		suite.Require().True(open, "adapter stopped before activation")
		suite.Require().Equal(Activation{ID: entry.ID, Revision: entry.ActionRevision}, got)
	case <-time.After(time.Second):
		suite.FailNow("valid action was not emitted")
	}
}

func (suite *desktopSuite) TestPrivateBusActionsValidateCapturedRevisionAndClosedIsNotHistory() {
	suite.Run("stale revision and grouped replacement", func() {
		f := suite.actionFixture()
		message := notifications.Message{
			Source: "same", Group: "same", Severity: notifications.Error,
			Title: "Error", Message: "safe",
		}
		first, call := suite.publish(f, message)
		suite.Equal("safe", call.body)
		suite.Equal(byte(2), call.hints["urgency"].Value())
		suite.Require().True(f.service.RegisterActionOwner(first.ID,
			[]notifications.Action{{ID: "retry", Label: "Retry", Kind: "retry", Enabled: true}},
			func(string) bool { return true },
		))
		suite.Require().False(f.service.ValidateAction(first.ID, first.ActionRevision))
		emitAction(suite.T(), f.bus, call.id, "default")
		control, next := suite.publish(f, notifications.Message{Severity: notifications.Warning, Title: "Control"})
		suite.expectActivation(f, control, next)
		message.Title, message.Message = "Updated", "updated"
		updated, replacement := suite.publish(f, message)
		suite.Require().Equal(first.ID, updated.ID)
		suite.expectActivation(f, updated, replacement)
		current, exists := f.service.Get(first.ID)
		suite.Require().True(exists)
		suite.False(current.Read)
		suite.Len(f.service.Snapshot(), 2)
	})
	suite.Run("closed before activation", func() {
		f := suite.actionFixture()
		closed, call := suite.publish(f, notifications.Message{Severity: notifications.Warning, Title: "Close"})
		emitClosed(suite.T(), f.bus, call.id)
		emitAction(suite.T(), f.bus, call.id, "default")
		control, next := suite.publish(f, notifications.Message{Severity: notifications.Warning, Title: "Control"})
		suite.expectActivation(f, control, next)
		current, exists := f.service.Get(closed.ID)
		suite.Require().True(exists)
		suite.False(current.Read)
		suite.Len(f.service.Snapshot(), 2)
	})
}

func (suite *desktopSuite) TestPrivateBusRejectsHostileSignalsAndDuplicateActivation() {
	f := suite.actionFixture()
	_, target := suite.publish(f, notifications.Message{Severity: notifications.Warning, Title: "Target"})
	other, err := dbus.Connect(f.bus.address)
	suite.Require().NoError(err)
	defer other.Close()
	suite.Require().NoError(other.Emit(objectPath, iface+".ActionInvoked", target.id, "default"))
	// Route the foreign signal before sending signals from the actual owner.
	_, err = daemonOwner(suite.T().Context(), other)
	suite.Require().NoError(err)
	conn := f.bus.conn
	suite.Require().NoError(conn.Emit(dbus.ObjectPath("/wrong"), iface+".ActionInvoked", target.id, "default"))
	suite.Require().NoError(conn.Emit(objectPath, iface+".ActionInvoked", int32(1), "default"))
	emitAction(suite.T(), f.bus, target.id, "details")
	control, next := suite.publish(f, notifications.Message{Severity: notifications.Warning, Title: "Control"})
	suite.expectActivation(f, control, next)
	emitAction(suite.T(), f.bus, next.id, "default")
	last, final := suite.publish(f, notifications.Message{Severity: notifications.Warning, Title: "Last"})
	suite.expectActivation(f, last, final)
}

func (suite *desktopSuite) TestPrivateBusRejectsActivationAfterServiceClose() {
	f := suite.actionFixture()
	live, call := suite.publish(f, notifications.Message{Severity: notifications.Warning, Title: "Live"})
	suite.Require().True(f.service.ValidateAction(live.ID, live.ActionRevision))
	f.service.Close()
	emitAction(suite.T(), f.bus, call.id, "default")
	select {
	case got := <-f.adapter.Actions():
		suite.Failf("activated closed service record", "%#v", got)
	case <-time.After(60 * time.Millisecond):
	}
}

func (suite *desktopSuite) TestPrivateBusOwnerRestartClearsReplacementMetadata() {
	t := suite.T()
	b := startPrivateBus(t, []string{"actions"})
	s := newHiddenService(t)
	a := Start(s)
	t.Cleanup(a.Stop)
	first, ok := s.Create(notifications.Message{
		Source: "fixture", Group: "save", Severity: notifications.Warning, Title: "first", Message: "one",
	})
	suite.Require().True(ok)
	waitFor(t, func() bool { return len(b.daemon.snapshot()) == 1 })
	newConn, err := dbus.Connect(b.address)
	if err != nil {
		t.Fatal(err)
	}
	defer newConn.Close()
	newDaemon := &fakeDaemon{caps: []string{"actions"}}
	if err = newConn.Export(newDaemon, objectPath, iface); err != nil {
		t.Fatal(err)
	}
	if _, err = b.conn.ReleaseName(busName); err != nil {
		t.Fatal(err)
	}
	reply, err := newConn.RequestName(busName, dbus.NameFlagDoNotQueue)
	suite.Require().NoError(err)
	suite.Require().Equal(dbus.RequestNameReplyPrimaryOwner, reply)
	repeated, ok := s.Create(notifications.Message{
		Source: "fixture", Group: "save", Severity: notifications.Error, Title: "after restart", Message: "two",
	})
	suite.Require().True(ok)
	suite.Require().Equal(first, repeated, "only the same record would reuse the old daemon ID")
	waitFor(t, func() bool { return len(newDaemon.snapshot()) == 1 })
	suite.Equal("after restart", newDaemon.snapshot()[0].title)
	if got := newDaemon.snapshot()[0].replaces; got != 0 {
		t.Fatalf("reused daemon ID after owner restart: %d", got)
	}
	if got := len(b.daemon.snapshot()); got != 1 {
		t.Fatalf("replayed old notifications after restart: %d calls", got)
	}
}

func (suite *desktopSuite) TestPrivateBusStopCancelsBlockedNotify() {
	t := suite.T()
	b := startPrivateBus(t, []string{"actions"})
	block := make(chan struct{})
	defer close(block)
	b.daemon.mu.Lock()
	b.daemon.block = block
	b.daemon.mu.Unlock()
	s := newHiddenService(t)
	a := Start(s)
	t.Cleanup(a.Stop)
	if _, ok := s.Create(notifications.Message{
		Severity: notifications.Warning, Title: "blocked", Message: "body",
	}); !ok {
		t.Fatal("create failed")
	}
	waitFor(t, func() bool { return len(b.daemon.snapshot()) == 1 })
	done := make(chan struct{})
	go func() { a.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not cancel and join blocked D-Bus call")
	}
	s.Close()
}

func (suite *desktopSuite) TestPrivateBusWithoutActionsIgnoresActivation() {
	t := suite.T()
	b := startPrivateBus(t, []string{"body"})
	s := newHiddenService(t)
	a := Start(s)
	t.Cleanup(a.Stop)
	_, ok := s.Create(notifications.Message{Severity: notifications.Warning, Title: "warning", Message: "body"})
	if !ok {
		t.Fatal("create failed")
	}
	waitFor(t, func() bool { return len(b.daemon.snapshot()) == 1 })
	if got := b.daemon.snapshot()[0].actions; len(got) != 0 {
		t.Fatalf("actions offered without capability: %#v", got)
	}
	emitAction(t, b, 1, "default")
	select {
	case got := <-a.Actions():
		t.Fatalf("accepted unsupported action: %#v", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func (suite *desktopSuite) TestPrivateBusMissingNotificationOwnerDegradesSafely() {
	t := suite.T()
	b := startPrivateBus(t, nil)
	if _, err := b.conn.ReleaseName(busName); err != nil {
		t.Fatal(err)
	}
	s := newHiddenService(t)
	id, ok := s.Create(notifications.Message{Severity: notifications.Warning, Title: "retained", Message: "internal"})
	if !ok {
		t.Fatal("create failed")
	}
	// The single worker can dequeue the second warning only after handling the first.
	_, ok = s.Create(notifications.Message{Severity: notifications.Warning, Title: "next"})
	suite.Require().True(ok)
	suite.Require().Len(s.DesktopEvents(), 2)
	a := Start(s)
	t.Cleanup(a.Stop)
	waitFor(t, func() bool { return len(s.DesktopEvents()) == 0 })
	a.Stop()
	if len(b.daemon.snapshot()) != 0 {
		t.Fatal("notified without daemon owner")
	}
	entry, exists := s.Get(id)
	if !exists || entry.Read {
		t.Fatalf("missing daemon altered internal record: %#v", entry)
	}
}
