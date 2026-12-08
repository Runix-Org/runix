package product

import (
	"runtime"

	qt "github.com/mappu/miqt/qt6"
)

// catalogState owns the one-row QML loading projection on the GUI thread.
// Catalog and search policy remain in their independently published snapshots.
type catalogState struct {
	model       *qt.QAbstractListModel
	loading     bool
	unavailable bool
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
	s.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{loadingRole: []byte("loading"), unavailableRole: []byte("unavailable")}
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
		default:
			return qt.NewQVariant()
		}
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
