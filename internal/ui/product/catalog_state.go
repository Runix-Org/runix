package product

import (
	"encoding/json"
	"runtime"
	"strings"

	"runix/internal/launchable"
	"runix/internal/shortcuts"

	qt "github.com/mappu/miqt/qt6"
)

// catalogState owns the one-row QML loading projection on the GUI thread.
// Catalog and search policy remain in their independently published snapshots.
type catalogState struct {
	model       *qt.QAbstractListModel
	loading     bool
	unavailable bool
	catalog     *launchable.Catalog
	groupID     string
}

func newCatalogState() *catalogState {
	s := &catalogState{model: qt.NewQAbstractListModel(), loading: true}
	s.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	const loadingRole = int(qt.UserRole) + 1
	const unavailableRole = loadingRole + 1
	const groupRole = unavailableRole + 1
	const commandRole = groupRole + 1
	s.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{
			loadingRole: []byte("loading"), unavailableRole: []byte("unavailable"),
			groupRole: []byte("group"), commandRole: []byte("command"),
		}
	})
	s.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 {
			return qt.NewQVariant()
		}
		switch role {
		case loadingRole:
			return qt.NewQVariant8(s.loading)
		case unavailableRole:
			return qt.NewQVariant8(s.unavailable)
		case groupRole:
			value := struct {
				ID    string `json:"id"`
				Title string `json:"title"`
				Icon  string `json:"icon"`
			}{ID: s.groupID}
			if s.groupID != "" {
				identity := launchable.Identity{ProviderID: "runix", ItemID: shortcuts.GroupCommandID(s.groupID)}
				if record, _, ok := s.catalog.Lookup(identity.String()); ok {
					value.Title = record.Title
					value.Icon = "runix-icon:" + strings.TrimPrefix(record.IconName, "runix-shortcut-group-")
				}
			}
			data, _ := json.Marshal(value)
			return qt.NewQVariant14(string(data))
		default:
			return qt.NewQVariant()
		}
	})
	s.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	s.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		s.groupID = value.ToString()
		s.refresh()
		return true
	})
	return s
}

func (s *catalogState) refresh() {
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := s.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	s.model.DataChanged(index, index)
}
