package product

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/shortcuts"
	"runix/internal/usage"

	"github.com/stretchr/testify/suite"
)

type shortcutGroupsSuite struct{ suite.Suite }

func TestShortcutGroupsSuite(t *testing.T) { suite.Run(t, new(shortcutGroupsSuite)) }

func (s *shortcutGroupsSuite) TestCommittedFormsRestoreCallerAndKeepCommandPreferences() {
	if runQtTestSubprocess(s.T()) {
		return
	}
	root, err := os.MkdirTemp("", "runix-group-callers-")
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
	group, err := store.CreateGroup(ctx, shortcuts.NewGroup("Work"))
	s.Require().NoError(err)
	member, err := store.Create(ctx, shortcuts.Shortcut{
		Name: "Member", URL: "https://example.invalid/member", GroupID: group.ID,
	})
	s.Require().NoError(err)
	s.Require().NoError(owner.Close(ctx))
	identity := launchable.Identity{ProviderID: "runix", ItemID: shortcuts.GroupCommandID(group.ID)}
	preferences := testPreferenceStore(s.T(), dataHome, usage.Environment{StateHome: filepath.Join(root, "STATE")})
	favorites, err := preferences.SetFavorite(ctx, identity, true)
	s.Require().NoError(err)
	aliases, err := preferences.SetAlias(ctx, identity, "workview")
	s.Require().NoError(err)
	original := document
	defer func() { document = original }()
	body := bytes.TrimSpace(original)
	driver := strings.ReplaceAll(shortcutGroupsDriver, "GROUP_ID_FIXTURE", group.ID)
	document = append(append([]byte(nil), body[:len(body)-1]...), []byte(driver)...)
	s.Require().NoError(Run([]string{"shortcut-groups-test", "-platform", "offscreen"}, Options{
		ActivationSocket: filepath.Join(root, "activation.sock"), InitialOperation: "show",
	}))
	owner, err = datadb.Open(ctx, datadb.Environment{DataHome: dataHome})
	s.Require().NoError(err)
	defer func() { s.NoError(owner.Close(ctx)) }()
	store, err = shortcuts.Open(ctx, owner)
	s.Require().NoError(err)
	snapshot, err := store.LoadSnapshot(ctx)
	s.Require().NoError(err)
	capture, err := snapshot.CaptureGroup(group.ID)
	s.Require().NoError(err)
	s.Equal("Work Renamed", capture.Group.Name)
	s.Equal("globe", capture.Group.Icon)
	s.True(capture.Group.ShowInRoot)
	s.False(capture.Group.IncludeInSearch)
	s.Equal(group.Revision+1, capture.Group.Revision)
	s.Require().Len(snapshot.Shortcuts, 1)
	s.Equal(member, snapshot.Shortcuts[0], "group editing must not rewrite its member")
	loadedFavorites, err := preferences.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal(favorites, loadedFavorites)
	loadedAliases, err := preferences.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Equal(aliases, loadedAliases)
	history, err := usage.Open(ctx, usage.Environment{StateHome: filepath.Join(root, "STATE")})
	s.Require().NoError(err)
	defer func() { s.NoError(history.Close(ctx)) }()
	counts, err := history.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), counts[identity].Count, "Open Group accounts once; forms add no usage")
	s.Equal(int64(1), counts[launchable.Identity{ProviderID: "runix", ItemID: "shortcuts-groups-manage"}].Count)
}

const shortcutGroupsDriver = `
    Timer {
        interval: 20; running: true; repeat: true
        property int stage: 0
        property int ticks: 0
        property var staleGroup: null
        property string managementInstance: ""
        function fail(message) {
            running = false
            console.error("Shortcut group callers stage " + stage + ": " + message)
            Qt.exit(80 + stage)
        }
        function draft(name, icon, rootFlag, searchFlag) {
            shortcutGroupForm.item.request("edit", {draft: {name: name, icon: icon,
                show_in_root: rootFlag, include_in_search: searchFlag}})
        }
        onTriggered: {
            if (++ticks > 350) { fail("timeout at " + currentScreen.type); return }
            const panel = groupManagementPanel.item
            switch (stage) {
            case 0:
                if (!window.visible || !shortcutStartupResolved || searchInfo.loading
                        || launchInfo.busy) return
                launchRepeater.itemAt(0).send({action: "runix-command", id: "shortcuts-groups-manage"})
                stage++; break
            case 1:
                if (currentScreen.type !== "shortcut-groups" || !panel || panel.info.status !== "ready") return
                if (panel.visibleRows.length !== 2 || panel.visibleRows[0].id !== "general"
                        || panel.visibleRows[0].member_count !== 0 || panel.visibleRows[1].member_count !== 1) {
                    fail("coherent groups/counts or General-first order lost"); return
                }
                managementInstance = String(currentScreen.id)
                panel.query = "Цщкл"
                stage++; break
            case 2:
                if (panel.visibleRows.length !== 1 || panel.selectedId !== "GROUP_ID_FIXTURE") return
                staleGroup = panel.captureTarget(panel.selectedId)
                const openGroup = contextActions.find(action => action.id === "open-group")
                if (!openGroup || openGroup.role !== "primary" || !openGroup.enabled
                        || !dispatchContextAction(openGroup, openGroup.context)) {
                    fail("shared Primary Open Group rejected"); return
                }
                stage++; break
            case 3:
                if (currentScreen.type !== "shortcuts-search" || searchInfo.loading) return
                if (shortcutGroupID !== "GROUP_ID_FIXTURE" || searchInfo.count !== 1) {
                    fail("Open Group bypassed its scoped command destination"); return
                }
                const copy = contextActions.find(action => action.id === "copy-url")
                if (!copy || !dispatchContextAction(copy, copy.context)) {
                    fail("member Copy URL rejected"); return
                }
                const clipboard = Qt.createQmlObject('import QtQuick; TextInput {}', window.contentItem)
                clipboard.paste()
                if (clipboard.text !== "https://example.invalid/member" || launchInfo.busy) {
                    fail("Copy URL did not copy the original URL without opening it"); return
                }
                clipboard.destroy()
                requestScreenExit(currentScreen.id)
                stage++; break
            case 4:
                if (currentScreen.type !== "shortcut-groups") return
                if (String(currentScreen.id) !== managementInstance || panel.query !== "Цщкл"
                        || panel.selectedId !== "GROUP_ID_FIXTURE") {
                    fail("group Back lost its actual management caller"); return
                }
                openGroupForm(panel.selectedId)
                stage++; break
            case 5:
                if (currentScreen.type !== "shortcut-group-form" || !shortcutGroupFormInfo.active) return
                if (!shortcutGroupFormInfo.editing || shortcutGroupFormInfo.name !== "Work") {
                    fail("Edit did not capture the committed group"); return
                }
                const iconControl = shortcutGroupForm.item.focusControl.KeyNavigation.tab
                if (!iconControl) return
                iconControl.clicked()
                stage = 26; break
            case 26:
                const picker = shortcutGroupForm.item.inspect().picker
                if (!picker || !picker.visible_rows.length) return
                if (!picker.opened || !picker.generation.length
                        || !picker.visible_rows.some(row => row.icon === "folder")) {
                    fail("default group icon is not available in the actual picker"); return
                }
                shortcutGroupForm.item.closePicker()
                draft("Work Renamed", "globe", true, false)
                stage = 6; break
            case 6:
                if (!shortcutGroupFormInfo.dirty || shortcutGroupFormInfo.name !== "Work Renamed") return
                requestScreenExit(currentScreen.id)
                stage++; break
            case 7:
                if (!confirmationDialog.item.active) return
                confirmationDialog.item.cancelControl.clicked()
                stage++; break
            case 8:
                if (confirmationActive) return
                if (!shortcutGroupFormInfo.active || shortcutGroupFormInfo.name !== "Work Renamed"
                        || !shortcutGroupFormInfo.show_in_root || shortcutGroupFormInfo.include_in_search) {
                    fail("dirty Cancel lost the captured draft"); return
                }
                window.close()
                stage = 24; break
            case 24:
                if (!confirmationDialog.item.active) return
                confirmationDialog.item.cancelControl.clicked()
                stage = 25; break
            case 25:
                if (confirmationActive) return
                if (!window.visible || !shortcutGroupFormInfo.active
                        || shortcutGroupFormInfo.name !== "Work Renamed") {
                    fail("native-close Cancel lost the visible group draft"); return
                }
                shortcutGroupForm.item.request("submit")
                stage = 9; break
            case 9:
                if (currentScreen.type !== "shortcut-groups" || !panel.visibleRows.length
                        || panel.visibleRows[0].name !== "Work Renamed") return
                if (String(currentScreen.id) !== managementInstance || panel.query !== "Цщкл"
                        || panel.selectedId !== "GROUP_ID_FIXTURE" || panel.visibleRows[0].icon !== "globe"
                        || panel.visibleRows[0].member_count !== 1 || panel.activate(staleGroup)) {
                    fail("commit lost caller identity/count/icon or accepted an obsolete capture"); return
                }
                panel.query = "NoMatchingGroup"
                stage++; break
            case 10:
                if (panel.visibleRows.length) return
                const create = contextActions.find(action => action.id === "create-group")
                if (!create || !create.enabled || !dispatchContextAction(create, create.context)) {
                    fail("Create unavailable without a selected result"); return
                }
                stage++; break
            case 11:
                if (currentScreen.type !== "shortcut-group-form" || !shortcutGroupFormInfo.active) return
                if (shortcutGroupFormInfo.editing || shortcutGroupFormInfo.icon !== "folder"
                        || shortcutGroupFormInfo.show_in_root || !shortcutGroupFormInfo.include_in_search) {
                    fail("new group defaults are wrong"); return
                }
                draft("General", "folder", false, true)
                stage++; break
            case 12:
                if (shortcutGroupFormInfo.name !== "General") return
                shortcutGroupForm.item.request("submit")
                stage++; break
            case 13:
                if (shortcutGroupFormInfo.busy || !shortcutGroupFormInfo.errors.name) return
                if (!shortcutGroupFormInfo.active || shortcutGroupFormInfo.name !== "General") {
                    fail("duplicate-name completion lost the draft"); return
                }
                draft("Another Group", "inbox", false, true)
                stage++; break
            case 14:
                if (shortcutGroupFormInfo.name !== "Another Group") return
                shortcutGroupForm.item.request("submit")
                stage++; break
            case 15:
                if (currentScreen.type !== "shortcut-groups" || shortcutGroupFormInfo.active) return
                if (panel.query !== "NoMatchingGroup" || panel.visibleRows.length) {
                    fail("create completion lost no-result caller query"); return
                }
                if (!openShortcutFormFromCommand("general")) {
                    fail("could not open a member draft over its management caller"); return
                }
                stage = 27; break
            case 27:
                if (!shortcutFormOpen || !shortcutFormInfo.active) return
                const memberName = shortcutForm.item.focusControl
                memberName.text = "Discarded member draft"
                memberName.textEdited()
                stage = 28; break
            case 28:
                if (!shortcutFormInfo.dirty) return
                requestScreenExit(currentScreen.id)
                stage = 29; break
            case 29:
                if (!confirmationActive) return
                confirmationDialog.item.confirmControl.clicked()
                stage = 30; break
            case 30:
                if (shortcutFormInfo.active || currentScreen.type !== "shortcut-groups"
                        || !contextualInputAllowed || confirmationRestorePending) return
                toggleActions()
                stage = 31; break
            case 31:
                if (!actionsPanel.opened) return
                const createAfterDiscard = contextActions.find(action => action.id === "create-group")
                if (!createAfterDiscard || !createAfterDiscard.enabled
                        || !actionsPanel.invoke(createAfterDiscard)) {
                    fail("a closed member draft disabled management Actions"); return
                }
                stage = 32; break
            case 32:
                if (!shortcutGroupFormOpen || !shortcutGroupFormInfo.active) return
                running = false
                Qt.quit()
                break
            }
        }
    }
}
`
