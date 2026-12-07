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

func (suite *desktopSuite) TestPrivateBusActionsValidateCapturedRevisionAndClosedIsNotHistory() {
	t := suite.T()
	b := startPrivateBus(t, []string{"actions"})
	s := newHiddenService(t)
	a := Start(s)
	t.Cleanup(a.Stop)
	id, ok := s.Create(notifications.Message{
		Source: "same", Group: "same", Severity: notifications.Error, Title: "Error", Message: "safe",
	})
	if !ok {
		t.Fatal("create failed")
	}
	waitFor(t, func() bool { return len(b.daemon.snapshot()) == 1 })
	call := b.daemon.snapshot()[0]
	if call.body != "safe" {
		t.Fatalf("plain body altered: %q", call.body)
	}
	if got := call.hints["urgency"].Value(); got != byte(2) {
		t.Fatalf("error urgency=%v", got)
	}
	entry, _ := s.Get(id)
	if !s.RegisterActionOwner(id,
		[]notifications.Action{{ID: "retry", Label: "Retry", Kind: "retry", Enabled: true}},
		func(string) bool { return true },
	) {
		t.Fatal("could not invalidate delivery revision")
	}
	other, err := dbus.Connect(b.address)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err = other.Emit(objectPath, iface+".ActionInvoked", uint32(1), "default"); err != nil {
		t.Fatal(err)
	}
	if err = b.conn.Emit(dbus.ObjectPath("/wrong"), iface+".ActionInvoked", uint32(1), "default"); err != nil {
		t.Fatal(err)
	}
	if err = b.conn.Emit(objectPath, iface+".ActionInvoked", int32(1), "default"); err != nil {
		t.Fatal(err)
	}
	emitAction(t, b, 1, "details")
	emitAction(t, b, 1, "default")
	select {
	case got := <-a.Actions():
		t.Fatalf("accepted stale or hostile action: %#v", got)
	case <-time.After(80 * time.Millisecond):
	}
	updated, ok := s.Create(notifications.Message{
		Source: "same", Group: "same", Severity: notifications.Error, Title: "Updated", Message: "updated",
	})
	if !ok || updated != id {
		t.Fatalf("failed grouped update: %d %d", updated, id)
	}
	waitFor(t, func() bool { return len(b.daemon.snapshot()) == 2 })
	entry, _ = s.Get(id)
	emitAction(t, b, 2, "default")
	select {
	case got := <-a.Actions():
		if got.ID != id || got.Revision != entry.ActionRevision {
			t.Fatalf("wrong activation: %#v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("valid action was not emitted")
	}
	emitClosed(t, b, 2)
	emitAction(t, b, 2, "default")
	select {
	case got := <-a.Actions():
		t.Fatalf("closed notification remained actionable: %#v", got)
	case <-time.After(60 * time.Millisecond):
	}
	current, exists := s.Get(id)
	if !exists || current.Read {
		t.Fatalf("closed signal altered record: %#v", current)
	}
	if len(s.Snapshot()) != 1 {
		t.Fatal("closed signal removed history")
	}
	s.Close()
	emitAction(t, b, 2, "default")
	select {
	case got := <-a.Actions():
		t.Fatalf("activated removed service record: %#v", got)
	case <-time.After(60 * time.Millisecond):
	}
}

func (suite *desktopSuite) TestPrivateBusOwnerRestartClearsReplacementMetadata() {
	t := suite.T()
	b := startPrivateBus(t, []string{"actions"})
	s := newHiddenService(t)
	a := Start(s)
	t.Cleanup(a.Stop)
	if _, ok := s.Create(notifications.Message{Severity: notifications.Warning, Title: "first", Message: "one"}); !ok {
		t.Fatal("create failed")
	}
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
	if _, err = newConn.RequestName(busName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Create(notifications.Message{
		Severity: notifications.Error, Title: "after restart", Message: "two",
	}); !ok {
		t.Fatal("create failed")
	}
	waitFor(t, func() bool { return len(newDaemon.snapshot()) == 1 })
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
		close(block)
		t.Fatal("Stop did not cancel and join blocked D-Bus call")
	}
	close(block)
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
