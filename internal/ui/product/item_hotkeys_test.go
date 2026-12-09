package product

import (
	"context"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"github.com/stretchr/testify/suite"
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
	"runix/internal/search"
	"runix/internal/ui/launcher"
)

type itemHotkeySuite struct{ suite.Suite }

type itemHotkeyProvider struct {
	id    string
	items []launchable.Item
	calls []string
}

func (p *itemHotkeyProvider) ID() string { return p.id }
func (p *itemHotkeyProvider) Start(_ context.Context, update func(launchable.ProviderUpdate)) error {
	snapshot, err := launchable.NewSnapshot(1, p.items, nil)
	if err != nil {
		return err
	}
	update(launchable.ProviderUpdate{Snapshot: snapshot})
	return nil
}

func (p *itemHotkeyProvider) Execute(_ context.Context, id string, _ uint64) (launchable.ExecutionResult, error) {
	p.calls = append(p.calls, id)
	if p.id == "note" {
		return launchable.ExecutionResult{Navigation: "note:" + id}, nil
	}
	return launchable.ExecutionResult{}, nil
}
func (*itemHotkeyProvider) Close() {}

func TestItemHotkeySuite(t *testing.T) { suite.Run(t, new(itemHotkeySuite)) }

func (s *itemHotkeySuite) TestDesktopShortcutAndNoteDispatchExactCatalogIdentity() {
	for _, tc := range []struct {
		provider, item, action string
		navigation             bool
	}{
		{"desktop", "/tmp/safe-app.desktop", "launch", false},
		{"shortcut", "https://example.invalid/path", "open", false},
		{"note", "note-uuid-123", "open", true},
	} {
		s.Run(tc.provider, func() { s.runItem(tc.provider, tc.item, tc.action, tc.navigation) })
	}
}

func (s *itemHotkeySuite) runItem(providerID, itemID, action string, navigation bool) {
	if runQtTestSubprocess(s.T()) {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	app := qt.NewQApplication([]string{"item-hotkey-test", "-platform", "offscreen"})
	defer app.Delete()
	engine := qml.NewQQmlApplicationEngine()
	defer engine.Delete()
	lifecycle, err := launcher.Install(engine, false, true)
	s.Require().NoError(err)
	defer lifecycle.Stop()
	engine.LoadData([]byte(`import QtQuick
Window { id: window; visible: false; Component.onCompleted: launcher.window = window }`))
	s.Require().Len(engine.RootObjects(), 1)
	window := engine.RootObjects()[0]
	provider := &itemHotkeyProvider{id: providerID, items: []launchable.Item{{
		ID: itemID, Title: itemID, Type: providerID, PrimaryAction: action,
		Fields: []search.Field{{Kind: search.FieldName, Value: itemID}},
	}}}
	registry, err := launchable.NewRegistry(provider)
	s.Require().NoError(err)
	defer registry.Close()
	published := make(chan struct{}, 1)
	s.Require().NoError(registry.Start(context.Background(), func(launchable.Update) {
		select {
		case published <- struct{}{}:
		default:
		}
	}))
	<-published
	posts := make(chan func(), 4)
	a := &launchAdapter{}
	a.controller = launchable.NewLaunchController(
		registry.Execute,
		func(callback func()) { posts <- callback },
		func(outcome launchable.LaunchOutcome) {
			current := a.externalCurrent()
			a.value.Busy = outcome.State.Busy
			if !outcome.State.Busy {
				a.commandGuard = nil
				a.commandActivated = nil
			}
			if outcome.Hide && current {
				lifecycle.HideAfterLaunch()
			}
		},
	)
	defer a.controller.Stop()
	lifecycle.SetBeforeShow(func() { a.controller.VisibilityChanged(true) })
	identity := launchable.Identity{ProviderID: providerID, ItemID: itemID}
	assignment := hotkeysettings.Assignment{Action: "command", ProviderID: providerID, ItemID: itemID}
	current, opened, counted, focused := true, 0, 0, 0
	a.setNavigationHandler(func(destination string, intent launchable.NavigationIntent,
		valid func() bool, complete func(bool),
	) {
		s.Equal("note:"+itemID, destination)
		s.Equal(launchable.NavigationRoot, intent)
		s.Require().True(valid())
		opened++
		complete(true)
	})
	a.controller.SetSuccessHandler(func(event launchable.Activation) {
		s.Equal(identity, event.Target.Identity)
		expected := launchable.QueryContext{}
		if navigation {
			expected.Navigation = launchable.NavigationRoot
		}
		s.Equal(expected, event.Query)
		counted++
	})
	activate := func(_ string, guard func() bool) { s.True(guard()); focused++ }
	valid := func() bool { return current }
	a.itemAdmission = func() bool { return false }
	s.False(a.requestItemHotkey(lifecycle, registry, assignment, valid, activate), "modal admission blocks execution")
	a.itemAdmission = func() bool { return true }
	s.True(a.requestItemHotkey(lifecycle, registry, assignment, valid, activate))
	s.False(a.requestItemHotkey(lifecycle, registry, assignment, valid, activate), "repeat does not queue")
	stage := 0
	timer := qt.NewQTimer2(engine.QObject)
	timer.OnTimeout(func() {
		select {
		case complete := <-posts:
			if stage == 0 {
				complete()
				s.Equal([]string{itemID}, provider.calls)
				s.Equal(1, counted)
				if navigation {
					s.Equal(1, opened)
					s.Equal(1, focused)
				} else {
					s.Zero(opened)
					s.Zero(focused)
					s.False(window.Property("visible").ToBool())
				}
				stage++
				qt.QCoreApplication_Quit()
			}
		default:
		}
	})
	timer.Start(5)
	s.Equal(0, qt.QApplication_Exec())
	s.Equal(1, stage)
}
