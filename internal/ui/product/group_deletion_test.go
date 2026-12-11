package product

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"runix/internal/confirmation"
	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/shortcuts"
	"runix/internal/usage"

	"github.com/stretchr/testify/suite"
)

type groupDeletionSuite struct{ suite.Suite }

func TestGroupDeletionSuite(t *testing.T) { suite.Run(t, new(groupDeletionSuite)) }

func (s *groupDeletionSuite) TestDisclosureTracksOnlyNewVisibility() {
	for _, members := range []bool{false, true} {
		for _, sourceRoot := range []bool{false, true} {
			for _, sourceSearch := range []bool{false, true} {
				for _, destination := range []bool{false, true} {
					capture := shortcuts.GroupCapture{
						Group: shortcuts.Group{
							Name: "Private", ShowInRoot: sourceRoot, IncludeInSearch: sourceSearch,
						},
						General: shortcuts.Group{ShowInRoot: destination, IncludeInSearch: destination},
					}
					if members {
						capture.Members = []shortcuts.GroupMember{{ID: "one", Revision: 1}}
					}
					request := groupDeletionRequest(capture, "screen")
					s.Equal(confirmation.Destructive, request.Kind)
					s.Equal(confirmation.CancelAction, request.InitialAction)
					s.Equal(members && !sourceRoot && destination, strings.Contains(request.Information, "Root Search"))
					s.Equal(members && !sourceSearch && destination,
						strings.Contains(request.Information, "Search Shortcuts"))
				}
			}
		}
	}
}

func (s *groupDeletionSuite) TestConfirmedDeletionRetainsCoveredDirtyChildAndMovedPreferences() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-group-delete-")
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(os.RemoveAll(root)) })
	for _, name := range []string{"CONFIG", "DATA", "STATE", "CACHE"} {
		s.T().Setenv("XDG_"+name+"_HOME", filepath.Join(root, name))
	}
	s.T().Setenv("XDG_DATA_DIRS", root)
	s.T().Setenv("XDG_CONFIG_DIRS", root)
	s.T().Setenv("QT_QUICK_BACKEND", "software")
	s.T().Setenv("QT_QUICK_CONTROLS_STYLE", "Basic")
	dataHome := filepath.Join(root, "DATA")
	seedShortcutOnboardingDismissed(s.T(), dataHome)
	ctx := context.Background()
	owner, err := datadb.Open(ctx, datadb.Environment{DataHome: dataHome})
	s.Require().NoError(err)
	store, err := shortcuts.Open(ctx, owner)
	s.Require().NoError(err)
	group := shortcuts.NewGroup("Private group")
	group.IncludeInSearch = false
	group, err = store.CreateGroup(ctx, group)
	s.Require().NoError(err)
	member, err := store.Create(ctx, shortcuts.Shortcut{
		Name: "Member", URL: "https://example.invalid/member", GroupID: group.ID,
	})
	s.Require().NoError(err)
	s.Require().NoError(owner.Close(ctx))
	command := launchable.Identity{ProviderID: "runix", ItemID: shortcuts.GroupCommandID(group.ID)}
	item := launchable.Identity{ProviderID: "shortcut", ItemID: member.ID}
	preferences := testPreferenceStore(s.T(), dataHome, usage.Environment{StateHome: filepath.Join(root, "STATE")})
	for _, id := range []launchable.Identity{command, item} {
		_, err = preferences.SetFavorite(ctx, id, true)
		s.Require().NoError(err)
	}
	_, err = preferences.SetAlias(ctx, command, "privateview")
	s.Require().NoError(err)
	_, err = preferences.SetAlias(ctx, item, "memberalias")
	s.Require().NoError(err)
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	driver := strings.ReplaceAll(groupDeletionDriver, "GROUP_ID_FIXTURE", group.ID)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(driver)...)
	s.Require().NoError(Run([]string{"group-deletion-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	owner, err = datadb.Open(ctx, datadb.Environment{DataHome: dataHome})
	s.Require().NoError(err)
	defer func() { s.NoError(owner.Close(ctx)) }()
	store, err = shortcuts.Open(ctx, owner)
	s.Require().NoError(err)
	snapshot, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	s.Require().Len(snapshot.Groups, 1)
	s.Require().Len(snapshot.Shortcuts, 1)
	member.GroupID, member.Revision = shortcuts.GeneralGroupID, member.Revision+1
	s.Equal(member, snapshot.Shortcuts[0])
	favorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{item}, favorites)
	aliases, err := preferences.LoadAliases(ctx)
	s.Require().NoError(err)
	s.NotContains(aliases, command)
	s.Equal("memberalias", aliases[item].Text)
}

const groupDeletionDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property var captured: null
        function fail(message) {
            running = false
            console.error("Group deletion stage " + stage + ": " + message)
            Qt.exit(110 + stage)
        }
        function remove() {
            const action = contextActions.find(value => value.id === "delete-group")
            if (!action || !action.enabled || !action.destructive || !dispatchContextAction(action, action.context))
                fail("Delete Group action rejected")
        }
        onTriggered: {
            if (++ticks > 400) { fail("timeout at " + currentScreen.type); return }
            const panel = groupManagementPanel.item
            switch (stage) {
            case 0:
                if (!window.visible || !shortcutStartupResolved || searchInfo.loading || launchInfo.busy) return
                installNavigationRoot("shortcuts-group:GROUP_ID_FIXTURE", "shortcuts-search", "GROUP_ID_FIXTURE")
                stage++; break
            case 1:
                if (searchInfo.loading || shortcutGroupID !== "GROUP_ID_FIXTURE") return
                if (!openShortcutFormFromCommand("GROUP_ID_FIXTURE")) { fail("scoped draft rejected"); return }
                stage++; break
            case 2:
                if (!shortcutFormInfo.active || !shortcutFormOpen) return
                shortcutForm.item.focusControl.text = "Unsaved child"
                shortcutForm.item.focusControl.textEdited()
                stage++; break
            case 3:
                if (!shortcutFormInfo.dirty) return
                launchRepeater.itemAt(0).send({action: "runix-command", id: "shortcuts-groups-manage"})
                stage++; break
            case 4:
                if (!shortcutGroupsOpen || !panel || panel.info.status !== "ready" || launchInfo.busy) return
                panel.select("general", 0)
                if (contextActions.some(value => value.id === "delete-group")) { fail("General is deletable"); return }
                panel.select("GROUP_ID_FIXTURE", 1)
                captured = panel.captureTarget(panel.selectedId)
                remove()
                stage++; break
            case 5:
                if (!confirmationActive || !confirmationDialog.item.active) return
                confirmationDialog.item.cancelControl.clicked()
                stage++; break
            case 6:
                if (confirmationActive || groupDeletion.active || groupDeletion.busy
                        || confirmationRestorePending) return
                if (!panel.info.rows.some(row => row.id === "GROUP_ID_FIXTURE")) { fail("Cancel changed data"); return }
                remove()
                stage++; break
            case 7:
                if (!confirmationActive || !confirmationDialog.item.active) return
                confirmationDialog.item.confirmControl.clicked()
                stage++; break
            case 8:
                if (confirmationActive || groupDeletion.busy || groupDeletion.active
                        || panel.info.rows.some(row => row.id === "GROUP_ID_FIXTURE")) return
                if (panel.activate(captured) || screenStack.some(entry => entry.type === "shortcuts-search")) {
                    fail("retired capture or covered group survived"); return
                }
                if (screenStack.length !== 2 || screenStack[0].type !== "shortcut-form" || !shortcutFormInfo.dirty) {
                    fail("covered dirty child lost or not reparented to root"); return
                }
                requestScreenExit(currentScreen.id)
                stage++; break
            case 9:
                if (!shortcutFormOpen || confirmationRestorePending) return
                if (!shortcutFormInfo.active || !shortcutFormInfo.dirty || screenStack.length !== 1
                        || !shortcutFormInfo.errors.group || shortcutFormInfo.can_submit) {
                    fail("deleted draft selection did not remain invalid"); return
                }
                requestScreenExit(currentScreen.id)
                stage++; break
            case 10:
                if (!confirmationActive) return
                confirmationDialog.item.cancelControl.clicked()
                stage++; break
            case 11:
                if (confirmationActive || confirmationRestorePending) return
                if (!shortcutFormOpen || !shortcutFormInfo.dirty) { fail("dirty Cancel lost child"); return }
                requestScreenExit(currentScreen.id)
                stage++; break
            case 12:
                if (!confirmationActive) return
                confirmationDialog.item.confirmControl.clicked()
                stage++; break
            case 13:
                if (window.visible || shortcutFormInfo.active) return
                running = false
                Qt.quit()
                break
            }
        }
    }
}
`
