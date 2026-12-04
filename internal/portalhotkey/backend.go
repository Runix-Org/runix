package portalhotkey

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/godbus/dbus/v5"

	"runix/internal/hotkeysettings"
)

// Backend owns one system-managed shortcut session. State locks never cover a
// D-Bus call or event delivery; cancellation and disable remain owner operations.
type Backend struct {
	conn         portalConnection
	version      uint32
	gate         chan struct{}
	mu           sync.Mutex
	closed       bool
	unavailable  bool
	policyClosed bool
	session      dbus.ObjectPath
	generation   uint64
	attempted    bool
	serial       uint64
	cancel       context.CancelFunc
	allowed      map[string]hotkeysettings.Assignment
	owned        map[string]uint64
	descriptions map[string]string
	events       chan hotkeysettings.Event
	done         chan struct{}
	closeOnce    sync.Once
	closeErr     error
}

// New discovers the public portal and probes an actual, initially unused session.
func New(ctx context.Context) (*Backend, error) {
	conn, err := newTransport(ctx)
	if err != nil {
		return nil, err
	}
	backend, err := newBackend(ctx, conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return backend, nil
}

func newBackend(ctx context.Context, conn portalConnection) (*Backend, error) {
	if conn == nil {
		return nil, errors.New("a portal connection is required")
	}
	session, err := conn.createSession(ctx)
	if err != nil {
		return nil, err
	}
	b := &Backend{
		conn: conn, version: conn.apiVersion(), session: session, generation: 1,
		gate: make(chan struct{}, 1), owned: make(map[string]uint64),
		descriptions: make(map[string]string), events: make(chan hotkeysettings.Event, 64), done: make(chan struct{}),
	}
	b.gate <- struct{}{}
	go b.readEvents()
	return b, nil
}

func (b *Backend) Version() uint32 { return b.version }
func (b *Backend) Capabilities() hotkeysettings.Capabilities {
	return hotkeysettings.Capabilities{
		Ownership: hotkeysettings.SystemManaged, Keyboard: true, PressRelease: true, InteractiveStartup: true,
		ExternalConfigure: b.version >= 2,
	}
}
func (b *Backend) Events() <-chan hotkeysettings.Event { return b.events }

func (b *Backend) Reconcile(ctx context.Context,
	assignments []hotkeysettings.Assignment,
) ([]hotkeysettings.BindingResult, error) {
	desired, byID, err := prepare(assignments)
	if err != nil {
		return nil, err
	}
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}
	b.mu.Lock()
	if b.closed || b.unavailable {
		b.mu.Unlock()
		return nil, unavailableError()
	}
	b.serial++
	serial := b.serial
	b.allowed = byID // Removed IDs stop dispatch before waiting for a running dialog.
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.done:
		return nil, unavailableError()
	case <-b.gate:
	}
	defer func() { b.gate <- struct{}{} }()
	b.mu.Lock()
	if b.serial != serial {
		b.mu.Unlock()
		return nil, context.Canceled
	}
	if b.closed || b.unavailable {
		b.mu.Unlock()
		return nil, unavailableError()
	}
	callCtx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	b.policyClosed = false
	session, attempted := b.session, b.attempted
	if attempted || len(desired) == 0 {
		b.session = ""
		clear(b.owned)
		clear(b.descriptions)
	}
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); b.cancel = nil; b.mu.Unlock() }()
	if (attempted || len(desired) == 0) && session != "" {
		if closeErr := b.conn.closeSession(session); closeErr != nil {
			_ = b.conn.Close()
			return nil, fmt.Errorf("close the previous shortcut session: %w", closeErr)
		}
		session = ""
	}
	if len(desired) == 0 {
		return nil, nil
	}
	if session == "" {
		session, err = b.conn.createSession(callCtx)
		if err != nil {
			return nil, b.operationError(err)
		}
		b.mu.Lock()
		b.session = session
		b.generation++
		b.attempted = false
		b.mu.Unlock()
	}
	// Retire unsuccessful ownership even if the portal retained historical settings.
	committed := false
	defer func() {
		if committed {
			return
		}
		b.mu.Lock()
		closeOwned := b.session == session
		if closeOwned {
			b.session = ""
			clear(b.owned)
			clear(b.descriptions)
		}
		b.mu.Unlock()
		if closeOwned {
			if closeErr := b.conn.closeSession(session); closeErr != nil {
				_ = b.conn.Close()
			}
		}
	}()
	if _, listErr := b.conn.list(callCtx, session); listErr != nil {
		return nil, b.operationError(listErr)
	}
	// The pre-Bind list is history only; Bind is attempted exactly once per session.
	shortcuts := make([]shortcut, 0, len(desired))
	for _, assignment := range desired {
		shortcuts = append(shortcuts, makeShortcut(assignment))
	}
	b.mu.Lock()
	b.attempted = true
	b.mu.Unlock()
	dialog := hotkeysettings.DialogContextFrom(callCtx)
	bound, err := b.conn.bind(callCtx, session, shortcuts, dialog.ParentWindow)
	if err != nil {
		return nil, b.operationError(err)
	}
	listed, listErr := b.conn.list(callCtx, session)
	if contextErr := callCtx.Err(); contextErr != nil {
		return nil, b.operationError(contextErr)
	}
	b.mu.Lock()
	if b.closed || b.unavailable || b.serial != serial || b.session != session || b.policyClosed {
		b.mu.Unlock()
		return nil, b.operationError(context.Canceled)
	}
	results := make([]hotkeysettings.BindingResult, 0, len(bound))
	for _, assignment := range desired {
		item, registered := listedShortcut(bound, assignment.ID)
		if !registered {
			continue
		}
		description := stringProperty(item.Properties, "trigger_description")
		if update, exists := listedShortcut(listed, assignment.ID); exists {
			if value, present := update.Properties["trigger_description"]; present {
				if text, valid := value.Value().(string); valid {
					description = text
				}
			}
		}
		b.owned[assignment.ID] = b.generation
		b.descriptions[assignment.ID] = description
		results = append(results, hotkeysettings.BindingResult{
			ID: assignment.ID, Status: hotkeysettings.ResultRegistered, Description: description,
			Generation: b.generation, Error: listErr,
		})
	}
	b.mu.Unlock()
	committed = true
	return results, nil
}

func (b *Backend) operationError(err error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.unavailable {
		return unavailableError()
	}
	if b.policyClosed {
		return &hotkeysettings.OperationError{
			Result: hotkeysettings.ResultRevoked, Interactive: true,
			Message: "The system closed the shortcut session. Retry setup explicitly.",
		}
	}
	return err
}

func prepare(assignments []hotkeysettings.Assignment) (
	[]hotkeysettings.Assignment, map[string]hotkeysettings.Assignment, error,
) {
	if len(assignments) > 32 {
		return nil, nil, errors.New("there are too many shortcut assignments")
	}
	seen := make(map[string]bool, len(assignments))
	desired := make([]hotkeysettings.Assignment, 0, len(assignments))
	byID := make(map[string]hotkeysettings.Assignment, len(assignments))
	for _, assignment := range assignments {
		if err := assignment.Validate(); err != nil {
			return nil, nil, err
		}
		if seen[assignment.ID] {
			return nil, nil, fmt.Errorf("duplicate shortcut assignment %q", assignment.ID)
		}
		seen[assignment.ID] = true
		if !assignment.Enabled || assignment.RetryReason != "" {
			continue
		}
		if assignment.Preferred != nil {
			if _, err := assignment.Preferred.XDG(); err != nil {
				return nil, nil, err
			}
		}
		desired = append(desired, assignment)
		byID[assignment.ID] = assignment
	}
	return desired, byID, nil
}

func makeShortcut(assignment hotkeysettings.Assignment) shortcut {
	label := "Show or hide runix"
	if assignment.Action == "command" {
		switch assignment.ItemID {
		case "settings":
			label = "Settings"
		case "create-shortcut":
			label = "Create shortcut"
		case "notifications-history":
			label = "Notifications History"
		case "translate":
			label = "Translate"
		}
	}
	properties := map[string]dbus.Variant{"description": dbus.MakeVariant(label)}
	if assignment.Preferred != nil {
		trigger, _ := assignment.Preferred.XDG() // prepare already validated serialization.
		properties["preferred_trigger"] = dbus.MakeVariant(trigger)
	}
	return shortcut{ID: assignment.ID, Properties: properties}
}

func listedShortcut(items []shortcut, id string) (shortcut, bool) {
	for _, item := range items {
		if item.ID == id {
			return item, true
		}
	}
	return shortcut{}, false
}

func stringProperty(properties map[string]dbus.Variant, key string) string {
	text, _ := properties[key].Value().(string)
	return text
}

func (b *Backend) Configure(ctx context.Context) error {
	if b.version < 2 {
		return &hotkeysettings.OperationError{
			Result:  hotkeysettings.ResultUnsupported,
			Message: "This portal does not support shortcut configuration.",
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.done:
		return unavailableError()
	case <-b.gate:
	}
	defer func() { b.gate <- struct{}{} }()
	b.mu.Lock()
	if b.closed || b.unavailable || b.session == "" {
		b.mu.Unlock()
		return unavailableError()
	}
	session := b.session
	callCtx, cancel := context.WithCancel(ctx)
	b.cancel = cancel
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); b.cancel = nil; b.mu.Unlock() }()
	dialog := hotkeysettings.DialogContextFrom(callCtx)
	return b.operationError(b.conn.configure(callCtx, session, dialog.ParentWindow, dialog.ActivationToken))
}

func (b *Backend) readEvents() {
	defer close(b.events)
	for {
		select {
		case <-b.done:
			return
		case signal, open := <-b.conn.events():
			if !open {
				b.handleUnavailable()
				return
			}
			if signal != nil {
				b.handleSignal(signal)
			}
		}
	}
}

func (b *Backend) handleUnavailable() {
	b.mu.Lock()
	if b.closed || b.unavailable {
		b.mu.Unlock()
		return
	}
	b.unavailable = true
	b.session = ""
	clear(b.owned)
	if b.cancel != nil {
		b.cancel()
	}
	b.mu.Unlock()
	b.emit(hotkeysettings.Event{
		Kind: "available", Available: false, Code: "portal_lost", Message: "The global shortcuts service stopped.",
	})
}

func (b *Backend) handleSignal(signal *dbus.Signal) {
	if signal.Name == "org.freedesktop.DBus.NameOwnerChanged" {
		b.handleUnavailable()
		return
	}
	if signal.Name == portalClosed {
		var details map[string]dbus.Variant
		if len(signal.Body) == 1 && dbus.Store(signal.Body, &details) == nil {
			b.handleClosed(signal.Path)
		}
		return
	}
	if signal.Path != desktopPath {
		return
	}
	switch signal.Name {
	case shortcutsInterface + ".Activated", shortcutsInterface + ".Deactivated":
		var session dbus.ObjectPath
		var id string
		var timestamp uint64
		var options map[string]dbus.Variant
		if len(signal.Body) != 4 || dbus.Store(signal.Body, &session, &id, &timestamp, &options) != nil {
			return
		}
		generation, valid := b.current(session, id)
		if !valid {
			return
		}
		phase := "pressed"
		if signal.Name == shortcutsInterface+".Deactivated" {
			phase = "released"
		}
		activation := hotkeysettings.ActivationContext{}
		if token := stringProperty(options, "activation_token"); token != "" {
			activation.Opaque = token
		}
		b.emit(hotkeysettings.Event{
			Kind: "activation", BindingID: id, Phase: phase,
			Timestamp: timestamp, Generation: generation, Context: activation,
		})
	case shortcutsInterface + ".ShortcutsChanged":
		var session dbus.ObjectPath
		var changes []shortcut
		if len(signal.Body) == 2 && dbus.Store(signal.Body, &session, &changes) == nil {
			b.handleChanged(session, changes)
		}
	}
}

func (b *Backend) current(session dbus.ObjectPath, id string) (uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	generation, registered := b.owned[id]
	_, enabled := b.allowed[id]
	return generation, registered && enabled && !b.closed && !b.unavailable && session == b.session && generation != 0
}

func (b *Backend) handleChanged(session dbus.ObjectPath, changes []shortcut) {
	b.mu.Lock()
	if session != b.session || b.closed || b.unavailable {
		b.mu.Unlock()
		return
	}
	results := make([]hotkeysettings.BindingResult, 0, len(changes))
	for _, item := range changes {
		generation, registered := b.owned[item.ID]
		if _, enabled := b.allowed[item.ID]; !registered || !enabled {
			continue
		}
		if value, present := item.Properties["trigger_description"]; present {
			if description, valid := value.Value().(string); valid {
				b.descriptions[item.ID] = description
			}
		}
		results = append(results, hotkeysettings.BindingResult{
			ID: item.ID, Status: hotkeysettings.ResultRegistered,
			Description: b.descriptions[item.ID], Generation: generation,
		})
	}
	b.mu.Unlock()
	if len(results) != 0 {
		b.emit(hotkeysettings.Event{Kind: "changed", Results: results})
	}
}

func (b *Backend) handleClosed(session dbus.ObjectPath) {
	b.mu.Lock()
	if session != b.session || b.closed {
		b.mu.Unlock()
		return
	}
	b.policyClosed = true
	b.session = ""
	if b.cancel != nil {
		b.cancel()
	}
	owned := b.owned
	b.owned = make(map[string]uint64)
	clear(b.descriptions)
	b.mu.Unlock()
	b.emit(hotkeysettings.Event{
		Kind: "session_closed", Code: "portal_session_closed",
		Message: "The system closed the shortcut session.",
	})
	for id, generation := range owned {
		b.emit(hotkeysettings.Event{
			Code: "portal_session_closed",
			Kind: "revoked", BindingID: id, Generation: generation,
			Message: "The system closed the shortcut session.",
		})
	}
}

func (b *Backend) emit(event hotkeysettings.Event) {
	select {
	case b.events <- event:
	case <-b.done:
	}
}

func (b *Backend) Close() error {
	b.closeOnce.Do(func() {
		close(b.done)
		b.mu.Lock()
		b.closed = true
		if b.cancel != nil {
			b.cancel()
		}
		session, unavailable := b.session, b.unavailable
		b.session = ""
		clear(b.owned)
		b.mu.Unlock()
		if session != "" && !unavailable {
			b.closeErr = b.conn.closeSession(session)
		}
		if err := b.conn.Close(); b.closeErr == nil {
			b.closeErr = err
		}
	})
	return b.closeErr
}
