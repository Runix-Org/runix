package shortcuts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"runix/internal/datadb"
)

const (
	GeneralGroupID   = datadb.GeneralGroupID
	DefaultGroupIcon = datadb.DefaultGroupIcon
)

const groupCommandPrefix = "shortcuts-group:"

// GroupCommandID returns the stable runix command ID for a shortcut group.
func GroupCommandID(id string) string { return groupCommandPrefix + id }

// GroupIDFromCommand returns the group ID encoded in a group command ID.
func GroupIDFromCommand(command string) (string, bool) {
	if !strings.HasPrefix(command, groupCommandPrefix) {
		return "", false
	}
	id := strings.TrimPrefix(command, groupCommandPrefix)
	if id == "" {
		return "", false
	}
	return id, true
}

// GroupCommands is a committed, coherent group catalog for command projection.
type GroupCommands struct {
	Generation uint64
	Groups     []Group
}

// GroupCommandsSource provides an owned update stream after the initial load succeeds.
type GroupCommandsSource interface {
	SubscribeGroupCommands() (<-chan GroupCommands, func())
}

// Group owns presentation and membership policy, not command preferences or history.
type Group struct {
	ID              string
	Revision        int64
	Name            string
	Icon            string
	ShowInRoot      bool
	IncludeInSearch bool
	System          bool
}

// GroupIcons returns the bounded identifiers of trusted bundled Lucide artwork.
func GroupIcons() []string { return []string{"folder", "link", "globe", "file-text", "inbox"} }

func NewGroup(name string) Group {
	return Group{Name: name, Icon: DefaultGroupIcon, IncludeInSearch: true}
}

// Snapshot observes groups and shortcuts in one DATA transaction. Values are caller-owned.
type Snapshot struct {
	Groups    []Group
	Shortcuts []Shortcut
}

// SnapshotUpdate reports the provider's committed snapshot availability and state.
// Err is set only when the initial DATA snapshot could not be loaded.
type SnapshotUpdate struct {
	Snapshot Snapshot
	Ready    bool
	Err      error
}

// GroupCapture binds deletion approval to exact membership and captured revisions.
// A nil Members slice is not an approved empty group; use CaptureGroup.
type GroupCapture struct {
	Group   Group
	General Group
	Members []GroupMember
}

type GroupMember struct {
	ID       string
	Revision int64
}

func (s Snapshot) CaptureGroup(id string) (GroupCapture, error) {
	for _, group := range s.Groups {
		if group.ID != id {
			continue
		}
		capture := GroupCapture{Group: group, Members: make([]GroupMember, 0)}
		for _, general := range s.Groups {
			if general.ID == GeneralGroupID {
				capture.General = general
				break
			}
		}
		if capture.General.ID == "" {
			return GroupCapture{}, ErrConflict
		}
		for _, item := range s.Shortcuts {
			if item.GroupID == id {
				capture.Members = append(capture.Members, GroupMember{ID: item.ID, Revision: item.Revision})
			}
		}
		slices.SortFunc(capture.Members, func(a, b GroupMember) int { return strings.Compare(a.ID, b.ID) })
		return capture, nil
	}
	return GroupCapture{}, ErrConflict
}

type groupValidation uint8

const (
	groupInvalidName groupValidation = 1 << iota
	groupInvalidIcon
	groupInvalidSystem
)

// ValidateGroup returns field-local errors without changing the supplied group.
// Name uniqueness is checked atomically when the repository commits the group.
func ValidateGroup(group Group) map[string]string {
	fields := groupValidationFields(group)
	if fields == 0 {
		return nil
	}
	result := make(map[string]string, 2)
	if fields&groupInvalidName != 0 {
		result["name"] = "Enter a valid single-line name."
	}
	if fields&groupInvalidSystem != 0 {
		result["name"] = "The General group name cannot change."
	}
	if fields&groupInvalidIcon != 0 {
		result["icon"] = "Choose an available icon."
	}
	return result
}

func groupValidationFields(group Group) groupValidation {
	name := strings.TrimSpace(group.Name)
	var fields groupValidation
	if name == "" || !utf8.ValidString(name) || hasLineOrControl(name) {
		fields |= groupInvalidName
	}
	if !validGroupIcon(group.Icon) {
		fields |= groupInvalidIcon
	}
	if (group.System && (group.ID != GeneralGroupID || name != "General")) ||
		(!group.System && group.ID == GeneralGroupID) {
		fields |= groupInvalidSystem
	}
	return fields
}

func validateGroup(group Group) (Group, string, error) {
	group.Name = strings.TrimSpace(group.Name)
	if groupValidationFields(group) != 0 {
		return Group{}, "", ErrValidation
	}
	return group, norm.NFC.String(cases.Fold().String(norm.NFC.String(group.Name))), nil
}

func validGroupIcon(icon string) bool {
	switch icon {
	case "folder", "link", "globe", "file-text", "inbox":
		return true
	default:
		return false
	}
}

func (s *Store) LoadSnapshot(ctx context.Context) (Snapshot, error) {
	var snapshot Snapshot
	err := s.owner.Read(ctx, func(tx *sql.Tx) error {
		var loadErr error
		snapshot, loadErr = loadSnapshot(ctx, tx)
		return loadErr
	})
	if err != nil {
		return Snapshot{}, mutationError("load groups and shortcuts", err)
	}
	return snapshot, nil
}

func loadSnapshot(ctx context.Context, tx *sql.Tx) (Snapshot, error) {
	groups, err := loadGroups(ctx, tx)
	if err != nil {
		return Snapshot{}, err
	}
	items, err := load(ctx, tx)
	if err != nil {
		return Snapshot{}, err
	}
	valid := make(map[string]bool, len(groups))
	for _, group := range groups {
		valid[group.ID] = true
	}
	for _, item := range items {
		if !valid[item.GroupID] {
			return Snapshot{}, errors.New("shortcut group is missing")
		}
	}
	return Snapshot{Groups: groups, Shortcuts: items}, nil
}

func loadGroups(ctx context.Context, tx *sql.Tx) (groups []Group, err error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id,revision,name,name_key,icon,show_in_root,include_in_search,system `+
			`FROM shortcut_groups ORDER BY name_key`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	groups = make([]Group, 0)
	general := false
	for rows.Next() {
		var group Group
		var key string
		var root, aggregate, system int
		if err = rows.Scan(&group.ID, &group.Revision, &group.Name, &key, &group.Icon,
			&root, &aggregate, &system); err != nil {
			return nil, err
		}
		group.ShowInRoot, group.IncludeInSearch, group.System = root == 1, aggregate == 1, system == 1
		validated, expected, validationErr := validateGroup(group)
		if validationErr != nil || validated != group || expected != key || group.ID == "" ||
			group.Revision < 1 || root < 0 || root > 1 || aggregate < 0 || aggregate > 1 || system < 0 || system > 1 {
			return nil, errors.New("shortcut groups contain an invalid record")
		}
		general = general || group.System
		groups = append(groups, group)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if !general {
		return nil, errors.New("built-in General shortcut group is missing")
	}
	return groups, nil
}

func (s *Store) CaptureGroup(ctx context.Context, id string) (GroupCapture, error) {
	snapshot, err := s.LoadSnapshot(ctx)
	if err != nil {
		return GroupCapture{}, err
	}
	return snapshot.CaptureGroup(id)
}

type groupMutation uint8

const (
	createGroup groupMutation = iota
	updateGroup
	deleteGroup
)

func (s *Store) CreateGroup(ctx context.Context, group Group) (Group, error) {
	result, _, err := s.mutateGroupSnapshot(ctx, createGroup, group, nil, Group{}, nil)
	return result, err
}

func (s *Store) UpdateGroup(ctx context.Context, group Group) (Group, error) {
	result, _, err := s.mutateGroupSnapshot(ctx, updateGroup, group, nil, Group{}, nil)
	return result, err
}

func (s *Store) DeleteGroupAndMove(
	ctx context.Context, capture GroupCapture, hook func(context.Context, *sql.Tx) error,
) error {
	_, _, err := s.mutateGroupSnapshot(ctx, deleteGroup, capture.Group, capture.Members, capture.General, hook)
	return err
}

func (s *Store) mutateGroupSnapshot(
	ctx context.Context, operation groupMutation, group Group, members []GroupMember,
	general Group, hook func(context.Context, *sql.Tx) error,
) (Group, Snapshot, error) {
	var key string
	var err error
	if operation == createGroup {
		if group.System {
			return Group{}, Snapshot{}, ErrValidation
		}
		group.ID, group.Revision = rand.Text(), 1
	} else if group.ID == "" || group.Revision < 1 || group.Revision == math.MaxInt64 {
		return Group{}, Snapshot{}, ErrConflict
	}
	if operation != deleteGroup {
		group, key, err = validateGroup(group)
		if err != nil {
			return Group{}, Snapshot{}, err
		}
	} else if group.ID == GeneralGroupID || group.System || members == nil {
		return Group{}, Snapshot{}, ErrValidation
	}
	var snapshot Snapshot
	err = s.owner.Write(ctx, func(tx *sql.Tx) error {
		switch operation {
		case createGroup:
			_, err = tx.ExecContext(ctx, `INSERT INTO shortcut_groups
    (id,revision,name,name_key,icon,show_in_root,include_in_search,system) VALUES(?,?,?,?,?,?,?,0)`,
				group.ID, group.Revision, group.Name, key, group.Icon, group.ShowInRoot, group.IncludeInSearch)
		case updateGroup:
			result, writeErr := tx.ExecContext(ctx, `UPDATE shortcut_groups SET revision=revision+1,
    name=?,name_key=?,icon=?,show_in_root=?,include_in_search=? WHERE id=? AND revision=? AND system=?`,
				group.Name, key, group.Icon, group.ShowInRoot, group.IncludeInSearch,
				group.ID, group.Revision, group.System)
			err = changed(result, writeErr)
			group.Revision++
		case deleteGroup:
			before, loadErr := loadSnapshot(ctx, tx)
			if loadErr != nil {
				return loadErr
			}
			current, captureErr := before.CaptureGroup(group.ID)
			if captureErr != nil {
				return captureErr
			}
			if current.Group.Revision != group.Revision || current.General.Revision != general.Revision ||
				!slices.Equal(current.Members, members) {
				return ErrConflict
			}
			for _, member := range current.Members {
				if member.Revision == math.MaxInt64 {
					return ErrConflict
				}
			}
			if _, err = tx.ExecContext(ctx, `UPDATE shortcuts SET group_id=?,revision=revision+1 WHERE group_id=?`,
				GeneralGroupID, group.ID); err != nil {
				return err
			}
			result, writeErr := tx.ExecContext(ctx,
				`DELETE FROM shortcut_groups WHERE id=? AND revision=? AND system=0`,
				group.ID, group.Revision)
			err = changed(result, writeErr)
			if err != nil {
				return err
			}
			identity := GroupCommandID(group.ID)
			for _, query := range []string{
				"DELETE FROM favorite_preferences WHERE provider_id=? AND item_id=?",
				"DELETE FROM alias_preferences WHERE provider_id=? AND item_id=?",
			} {
				if _, err = tx.ExecContext(ctx, query, "runix", identity); err != nil {
					return err
				}
			}
			if hook != nil {
				if err = hook(ctx, tx); err != nil {
					return err
				}
			}
		default:
			return ErrValidation
		}
		if err != nil {
			return err
		}
		snapshot, err = loadSnapshot(ctx, tx)
		return err
	})
	if err != nil {
		return Group{}, Snapshot{}, mutationError("save shortcut group", err)
	}
	return group, snapshot, nil
}
