package product

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/launchable"
	"runix/internal/ui/icons"
	"runix/internal/ui/searchview"
	"runix/internal/usage"
)

type aliasCommand struct {
	Action     string `json:"action"`
	ID         string `json:"id"`
	Generation uint64 `json:"generation"`
	Operation  uint64 `json:"operation"`
	Instance   uint64 `json:"instance"`
	Revision   uint64 `json:"revision"`
	Text       string `json:"text"`
}
type aliasEditor struct {
	active, editing, touched, submitted                      bool
	instance, revision, submitSequence, completed, operation uint64
	identity                                                 launchable.Identity
	title, icon, text, errText                               string
}
type aliasAdapter struct {
	model                   *qt.QAbstractListModel
	history                 *usage.Session
	results                 *searchview.Adapter
	catalog                 func() *launchable.Catalog
	icons                   *icons.Source
	previous, aliasSource   *usage.AliasSnapshot
	aliasValues             map[string]string
	editor                  aliasEditor
	removeOperation, nextID uint64
}

func installAliases(engine *qml.QQmlApplicationEngine, history *usage.Session,
	results *searchview.Adapter, catalog func() *launchable.Catalog, iconSource *icons.Source,
) *aliasAdapter {
	a := &aliasAdapter{
		model: qt.NewQAbstractListModel2(engine.QObject), history: history,
		results: results, catalog: catalog, icons: iconSource, previous: history.Aliases(),
	}
	const snap = int(qt.UserRole) + 1
	const cmd = snap + 1
	a.model.OnRowCount(func(p *qt.QModelIndex) int {
		if p.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snap: []byte("snapshot"), cmd: []byte("command")}
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, i *qt.QModelIndex) qt.ItemFlag {
		return super(i) | qt.ItemIsEditable
	})
	a.model.OnData(func(i *qt.QModelIndex, r int) *qt.QVariant {
		if !i.IsValid() || i.Row() != 0 || r != snap {
			return qt.NewQVariant()
		}
		b, _ := json.Marshal(a.snapshot())
		return qt.NewQVariant14(string(b))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		i *qt.QModelIndex, v *qt.QVariant, r int,
	) bool {
		if !i.IsValid() || i.Row() != 0 || r != cmd {
			return false
		}
		var c aliasCommand
		if json.Unmarshal([]byte(v.ToString()), &c) != nil {
			return false
		}
		return a.command(c)
	})
	engine.RootContext().SetContextProperty("aliasState", a.model.QObject)
	return a
}

func (a *aliasAdapter) snapshot() map[string]any {
	s := a.history.Aliases()
	op := s.Operation()
	if s != a.aliasSource {
		m := make(map[string]string, s.Len())
		if s.Known() {
			for i := range s.Len() {
				e := s.At(i)
				m[e.Identity.String()] = e.Alias.Text
			}
		}
		a.aliasSource, a.aliasValues = s, m
	}
	busy := op.Pending || a.history.Favorites().Operation().Pending
	e := a.editor
	return map[string]any{
		"known": s.Known(), "pending": busy, "operation": op.ID,
		"active": e.active, "instance": e.instance, "revision": e.revision,
		"busy": busy, "editing": e.editing, "title": e.title, "icon": e.icon,
		"text": e.text, "error": e.errText, "touched": e.touched, "submitted": e.submitted,
		"submit_sequence": e.submitSequence, "completed": e.completed, "aliases": a.aliasValues,
	}
}

func (a *aliasAdapter) command(c aliasCommand) bool {
	s := a.history.Aliases()
	if a.history.Favorites().Operation().Pending {
		return false
	}
	switch c.Action {
	case "open":
		if a.editor.active || !s.Known() || s.Operation().Pending || s.Operation().ID != c.Operation {
			return false
		}
		d, ok := a.results.CaptureTarget(c.ID, c.Generation)
		if !ok {
			return false
		}
		r, t, ok := a.catalog().Lookup(c.ID)
		if !ok || r.CatalogGeneration != d.CatalogGeneration || r.ProviderID != d.ProviderID ||
			!aliasEligible(t.Identity) {
			return false
		}
		v, editing := s.Get(t.Identity)
		a.nextID++
		if a.nextID == 0 {
			a.nextID++
		}
		a.editor = aliasEditor{
			active: true, editing: editing, instance: a.nextID, identity: t.Identity,
			title: r.Title, icon: a.icons.URL(r.IconName, r.IconPath), text: v.Text,
		}
		a.publish()
		return true
	case "remove":
		if a.editor.active || !s.Known() || s.Operation().Pending || s.Operation().ID != c.Operation {
			return false
		}
		d, ok := a.results.CaptureTarget(c.ID, c.Generation)
		if !ok {
			return false
		}
		r, t, ok := a.catalog().Lookup(c.ID)
		if !ok || r.CatalogGeneration != d.CatalogGeneration || r.ProviderID != d.ProviderID ||
			!aliasEligible(t.Identity) {
			return false
		}
		if _, ok := s.Get(t.Identity); !ok {
			return false
		}
		id, err := a.history.RemoveAlias(t.Identity)
		if err != nil {
			return false
		}
		a.removeOperation = id
		a.publish()
		return true
	case "edit":
		if !a.validEditorCommand(c) || s.Operation().Pending {
			return false
		}
		a.editor.text = c.Text
		a.editor.touched = true
		a.editor.revision++
		if _, err := usage.NormalizeAlias(c.Text); err != nil {
			a.editor.errText = aliasValidationMessage(err)
		} else {
			a.editor.errText = ""
		}
		a.publish()
		return true
	case "cancel":
		if !a.validEditorCommand(c) || s.Operation().Pending {
			return false
		}
		a.editor = aliasEditor{instance: a.editor.instance, completed: a.editor.completed}
		a.publish()
		return true
	case "submit":
		if !a.validEditorCommand(c) || s.Operation().Pending || !s.Known() {
			return false
		}
		a.editor.text = c.Text
		a.editor.submitted = true
		a.editor.submitSequence++
		requested, err := usage.NormalizeAlias(c.Text)
		if err != nil {
			a.editor.errText = aliasValidationMessage(err)
			a.editor.revision++
			a.publish()
			return false
		}
		_, t, ok := a.catalog().Lookup(a.editor.identity.String())
		if !ok || t.Identity != a.editor.identity {
			a.editor.errText = "This item is unavailable. Cancel and select it again."
			a.editor.revision++
			a.publish()
			return false
		}
		if owner, exists := s.LookupKey(requested.Key); exists && owner.Identity != a.editor.identity {
			a.localConflict(owner)
			a.editor.revision++
			a.publish()
			return false
		}
		if saved, exists := s.Get(a.editor.identity); exists && saved == requested {
			a.editor = aliasEditor{instance: a.editor.instance, completed: a.editor.completed + 1}
			a.publish()
			return true
		}
		id, err := a.history.SetAlias(a.editor.identity, c.Text)
		if err != nil {
			a.setSaveError(err)
			a.editor.revision++
			a.publish()
			return false
		}
		a.editor.operation = id
		a.publish()
		return true
	default:
		return false
	}
}

func aliasValidationMessage(err error) string {
	switch {
	case strings.Contains(err.Error(), "empty"):
		return "Enter an alias."
	case strings.Contains(err.Error(), "too long"):
		return "Use no more than 64 characters."
	default:
		return "Use letters, numbers, and spaces only."
	}
}

func (a *aliasAdapter) localConflict(e usage.AliasEntry) {
	name := "owner unavailable (" + e.Identity.ProviderID + "/" + e.Identity.ItemID + ")"
	if r, _, ok := a.catalog().Lookup(e.Identity.String()); ok && r.Title != "" {
		name = r.Title
	}
	a.editor.errText = fmt.Sprintf("Alias %q is already assigned to %s.", e.Alias.Text, name)
}

func (a *aliasAdapter) setSaveError(err error) {
	var c *usage.AliasConflictError
	if errors.As(err, &c) {
		a.localConflict(usage.AliasEntry{Identity: c.Identity, Alias: c.Alias})
		return
	}
	a.editor.errText = "Could not save this alias. Your draft is still here. " + err.Error()
}

func aliasEligible(i launchable.Identity) bool {
	switch i.ProviderID {
	case "desktop", "shortcut", "runix":
		return i.ItemID != ""
	default:
		return false
	}
}

func (a *aliasAdapter) validEditorCommand(c aliasCommand) bool {
	return a.editor.active && c.Instance == a.editor.instance && c.Revision == a.editor.revision
}

func (a *aliasAdapter) catalogChanged() {
	if !a.editor.active {
		return
	}
	_, t, ok := a.catalog().Lookup(a.editor.identity.String())
	if !ok || t.Identity != a.editor.identity {
		a.editor.errText = "This item is unavailable. Cancel and select it again."
		a.publish()
	}
}

func (a *aliasAdapter) publish() {
	if a.model == nil {
		return
	}
	p := qt.NewQModelIndex()
	defer p.Delete()
	i := a.model.Index(0, 0, p)
	runtime.SetFinalizer(i, nil)
	defer i.Delete()
	a.model.DataChanged(i, i)
}

func (a *aliasAdapter) refresh() bool {
	s, prev := a.history.Aliases(), a.previous
	a.previous = s
	op := s.Operation()
	if op.Pending || !s.Known() {
		a.publish()
		return false
	}
	if a.editor.operation != 0 && op.ID == a.editor.operation {
		if op.Err != nil {
			a.setSaveError(op.Err)
			a.editor.operation = 0
			a.editor.revision++
			a.publish()
			return false
		}
		a.editor = aliasEditor{instance: a.editor.instance, completed: a.editor.completed + 1}
		a.publish()
		if a.results != nil {
			a.results.RefreshCatalog(false)
		}
		return true
	}
	if a.removeOperation != 0 && op.ID == a.removeOperation {
		a.removeOperation = 0
		if op.Err == nil {
			a.publish()
			if a.results != nil {
				a.results.RefreshCatalog(false)
			}
			return true
		}
	}
	if op.Err != nil && prev != nil && prev.Operation().ID != op.ID &&
		a.editor.active && a.editor.identity == op.Identity {
		a.setSaveError(op.Err)
		a.editor.revision++
	}
	a.publish()
	return false
}
