// Package settingsnavigation adapts settings view state to Qt.
package settingsnavigation

import (
	"encoding/json"
	"runtime"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/settingsnavigation"
)

const (
	snapshotRole = int(qt.UserRole) + 1
	commandRole  = snapshotRole + 1
)

// Adapter owns the GUI-thread model and current settings view state.
type Adapter struct {
	model       *qt.QAbstractListModel
	viewState   *settingsnavigation.State
	revision    uint64
	resolved    *settingsnavigation.Route
	searchQuery string
}

type snapshot struct {
	Current       settingsnavigation.Entry          `json:"current"`
	Pages         []settingsnavigation.PageInfo     `json:"pages"`
	Revision      uint64                            `json:"revision"`
	Resolved      *settingsnavigation.Route         `json:"resolved"`
	SearchQuery   string                            `json:"searchQuery"`
	SearchResults []settingsnavigation.SearchResult `json:"searchResults"`
}

type command struct {
	Action string                   `json:"action"`
	Route  settingsnavigation.Route `json:"route"`
	View   settingsnavigation.View  `json:"view"`
	Query  string                   `json:"query"`
}

// Install exposes settingsNavigation. Commands are assigned through OnSetData.
func Install(engine *qml.QQmlApplicationEngine) *Adapter {
	state, _ := settingsnavigation.NewState(settingsnavigation.Route{Page: settingsnavigation.General})
	a := &Adapter{viewState: state}
	model := qt.NewQAbstractListModel2(engine.QObject)
	a.model = model
	model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		b, _ := json.Marshal(a.state())
		return qt.NewQVariant14(string(b))
	})
	model.OnSetData(func(
		_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var c command
		if json.Unmarshal([]byte(value.ToString()), &c) != nil {
			return false
		}
		accepted := a.dispatch(c)
		if accepted {
			if c.Action != "search" {
				a.revision++
			}
			parent := qt.NewQModelIndex()
			defer parent.Delete()
			row := model.Index(0, 0, parent)
			runtime.SetFinalizer(row, nil)
			defer row.Delete()
			model.DataChanged(row, row)
		}
		return accepted
	})
	engine.RootContext().SetContextProperty("settingsNavigation", model.QObject)
	return a
}

func (a *Adapter) state() snapshot {
	return snapshot{
		Current: a.viewState.Current(), Pages: settingsnavigation.Pages(), Revision: a.revision, Resolved: a.resolved,
		SearchQuery: a.searchQuery, SearchResults: settingsnavigation.Search(a.searchQuery),
	}
}

func (a *Adapter) dispatch(c command) bool {
	switch c.Action {
	case "search":
		a.searchQuery = c.Query
		return true
	case "resolve":
		route, err := settingsnavigation.Resolve(c.Route)
		if err != nil {
			return false
		}
		a.resolved = &route
		return true
	case "route":
		_, err := a.viewState.Navigate(c.Route)
		return err == nil
	case "saveView":
		a.viewState.SaveView(c.View)
		return true
	default:
		return false
	}
}
