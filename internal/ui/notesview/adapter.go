// Package notesview adapts Notes sessions and search to a bounded QML model.
package notesview

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
	"runix/internal/launchable"
	"runix/internal/markdown"
	"runix/internal/notes"
	"runix/internal/notifications"
	markdownview "runix/internal/ui/markdown"
	"runix/internal/usage"
)

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
	pageSize = 100
)

type row struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Key      string `json:"key"`
	Section  string `json:"section"`
	Favorite bool   `json:"favorite"`
}
type snapshot struct {
	ID                string     `json:"id"`
	Key               string     `json:"key"`
	Source            string     `json:"source"`
	Title             string     `json:"title"`
	State             string     `json:"state"`
	Error             string     `json:"error"`
	Busy              bool       `json:"busy"`
	Rows              []row      `json:"rows"`
	Query             string     `json:"query"`
	AcceptedQuery     string     `json:"acceptedQuery"`
	PreviewLoading    bool       `json:"previewLoading"`
	Selected          string     `json:"selected"`
	Detail            string     `json:"detail"`
	Offset            int        `json:"offset"`
	HasMore           bool       `json:"hasMore"`
	Revision          int64      `json:"revision"`
	Sequence          uint64     `json:"sequence"`
	Favorite          bool       `json:"favorite"`
	ExitSequence      uint64     `json:"exitSequence"`
	QuitSequence      uint64     `json:"quitSequence"`
	DuplicateID       string     `json:"duplicateID"`
	ImageBusy         bool       `json:"imageBusy"`
	ImageError        string     `json:"imageError"`
	ImageInput        string     `json:"imageInput"`
	ImageEdit         *imageEdit `json:"imageEdit"`
	PasteTextSequence uint64     `json:"pasteTextSequence"`
}
type command struct {
	Action    string `json:"action"`
	ID        string `json:"id"`
	Text      string `json:"text"`
	Query     string `json:"query"`
	Offset    int    `json:"offset"`
	Instance  uint64 `json:"instance"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Operation uint64 `json:"operation"`
}
type prepared struct {
	destination string
	session     *notes.Session
	content     string
}

// Adapter owns one GUI-thread model and background workers. Prepare never touches Qt.
type Adapter struct {
	store               *notes.Store
	initialErr          error
	history             *usage.Session
	publisher           notifications.Publisher
	confirmations       *confirmation.Service
	model               *qt.QAbstractListModel
	state               snapshot
	editErr             error
	encoded             string
	prepareMu           sync.Mutex
	mu                  sync.Mutex
	prepared            *prepared
	current             *notes.Session
	currentID           string
	workCtx             context.Context
	cancel              context.CancelFunc
	workers             sync.WaitGroup
	generation          atomic.Uint64
	previewGeneration   atomic.Uint64
	previewCancel       context.CancelFunc
	stopped             atomic.Bool
	stopOnce            sync.Once
	searchCancel        context.CancelFunc
	sessions            map[*notes.Session]struct{}
	shutdownOK          atomic.Bool
	shutdownRunning     atomic.Bool
	watchCancels        map[*notes.Session]context.CancelFunc
	engine              *qml.QQmlApplicationEngine
	imageDialog         *qt.QFileDialog
	imageCancel         context.CancelFunc
	imageOperation      uint64
	imageRollbackSource string
	imageSequence       uint64
}

// Install exposes notesState. initialErr keeps the Notes list usable when DATA is unavailable.
func Install(engine *qml.QQmlApplicationEngine, store *notes.Store, initialErr error,
	history *usage.Session, publisher notifications.Publisher, confirmations *confirmation.Service,
) (*Adapter, error) {
	if engine == nil {
		return nil, errors.New("notes view requires a QML engine")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &Adapter{
		store: store, history: history, publisher: publisher, confirmations: confirmations,
		engine: engine,
		model:  qt.NewQAbstractListModel(), workCtx: ctx, cancel: cancel,
		initialErr:   initialErr,
		state:        snapshot{State: "list", Rows: []row{}, Error: errorText(initialErr)},
		sessions:     make(map[*notes.Session]struct{}),
		watchCancels: make(map[*notes.Session]context.CancelFunc),
	}
	runtime.SetFinalizer(a.model, nil)
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent != nil && parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if index == nil || !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(a.encoded)
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped.Load() || index == nil || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var c command
		if json.Unmarshal([]byte(value.ToString()), &c) != nil {
			return false
		}
		a.dispatch(c)
		return true
	})
	a.publish()
	if err := markdownview.SetAttachmentResolver(engine, a.resolveImage); err != nil {
		a.cancel()
		a.model.Delete()
		return nil, fmt.Errorf("install Notes images: %w", err)
	}
	engine.RootContext().SetContextProperty("notesState", a.model.QObject)
	return a, nil
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *Adapter) publish() {
	encoded, err := json.Marshal(a.state)
	if err != nil {
		return
	}
	a.encoded = string(encoded)
	parent := qt.NewQModelIndex()
	runtime.SetFinalizer(parent, nil)
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}
func (a *Adapter) setError(err error) { a.state.Error = errorText(err); a.publish() }

// Prepare constructs/flushes editor sessions off the GUI thread; unknown destinations are ignored.
func (a *Adapter) Prepare(ctx context.Context, destination string) error {
	a.prepareMu.Lock()
	defer a.prepareMu.Unlock()
	if !isNotesDestination(destination) {
		return nil
	}
	if a.stopped.Load() || a.shutdownRunning.Load() || a.shutdownOK.Load() {
		return errors.New("the Notes view is closed")
	}
	if a.store == nil && destination != "notes-search" && destination != "notes-open-last" {
		return errors.New("cannot use Notes because data storage did not open")
	}
	a.mu.Lock()
	previous := a.prepared
	a.prepared = nil
	current := a.current
	a.mu.Unlock()
	if previous != nil && previous.session != nil && previous.session != current {
		a.closeUncommitted(previous.session)
	}
	id := ""
	switch {
	case destination == "notes-search":
	case destination == "notes-create":
	case destination == "notes-open-last":
		if a.history != nil && a.store != nil {
			snap := a.history.Snapshot()
			var candidates []struct {
				id    string
				stamp int64
			}
			for key, stamp := range snap.LastSuccess {
				identity, err := launchable.ParseIdentity(key)
				if err == nil && identity.ProviderID == "note" {
					candidates = append(candidates, struct {
						id    string
						stamp int64
					}{identity.ItemID, stamp})
				}
			}
			sort.Slice(candidates, func(i, j int) bool { return candidates[i].stamp > candidates[j].stamp })
			for _, candidate := range candidates {
				if _, err := a.store.Get(ctx, candidate.id); err == nil {
					id = candidate.id
					break
				} else if !errors.Is(err, notes.ErrNotFound) {
					return err
				}
			}
		}
	case strings.HasPrefix(destination, "note:"):
		id = strings.TrimPrefix(destination, "note:")
	default:
		return nil
	}
	if id != "" {
		if _, err := a.store.Get(ctx, id); err != nil {
			if errors.Is(err, notes.ErrNotFound) && destination == "notes-open-last" {
				id = ""
			} else {
				return err
			}
		}
	}
	var session *notes.Session
	var content string
	if id != "" || destination == "notes-create" {
		var err error
		session, err = a.store.Editors().Open(ctx, id)
		if err != nil {
			return err
		}
		content = session.Snapshot().Content
		if err := ctx.Err(); err != nil {
			if session != current {
				a.closeUncommitted(session)
			}
			return err
		}
	}
	a.mu.Lock()
	if a.stopped.Load() {
		a.mu.Unlock()
		if session != nil && session != current {
			a.closeUncommitted(session)
		}
		return errors.New("the Notes view is closed")
	}
	old := a.current
	a.mu.Unlock()
	if old != nil && old != session {
		a.cancelImagePreparation()
		if err := old.Flush(ctx); err != nil {
			if session != nil && session != old {
				a.closeUncommitted(session)
			}
			return fmt.Errorf("save the current note before opening another: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		if session != nil && session != current {
			a.closeUncommitted(session)
		}
		return err
	}
	a.mu.Lock()
	if a.stopped.Load() {
		a.mu.Unlock()
		if session != nil && session != old {
			a.closeUncommitted(session)
		}
		return errors.New("the Notes view is closed")
	}
	if err := ctx.Err(); err != nil {
		a.mu.Unlock()
		if session != nil && session != current {
			a.closeUncommitted(session)
		}
		return err
	}
	if session != nil {
		a.sessions[session] = struct{}{}
	}
	a.prepared = &prepared{destination: destination, session: session, content: content}
	a.mu.Unlock()
	return nil
}

// CurrentID is the identity for successful note-opening accounting.
func (a *Adapter) CurrentID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current == nil {
		return ""
	}
	return a.current.Snapshot().Note.ID
}

func (a *Adapter) closeUncommitted(s *notes.Session) {
	if err := s.Close(context.Background(), true); err != nil {
		return
	}
	a.mu.Lock()
	delete(a.sessions, s)
	a.mu.Unlock()
}

// CancelPrepared releases a prepared-only session after navigation is rejected.
func (a *Adapter) CancelPrepared(destination string) {
	a.mu.Lock()
	p := a.prepared
	if p == nil || (destination != "" && p.destination != destination) {
		a.mu.Unlock()
		return
	}
	a.prepared = nil
	current := a.current
	a.mu.Unlock()
	if p.session == nil || p.session == current {
		return
	}
	a.workers.Add(1)
	go func() { defer a.workers.Done(); a.closeUncommitted(p.session) }()
}

func isNotesDestination(d string) bool {
	return d == "notes-search" || d == "notes-create" || d == "notes-open-last" || strings.HasPrefix(d, "note:")
}

// PreparedID returns the ID of an editor destination, or empty for a list fallback.
func (a *Adapter) PreparedID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.prepared == nil || a.prepared.session == nil {
		return ""
	}
	return a.prepared.session.Snapshot().Note.ID
}

// CommitNavigation applies prepared state only after the navigator successfully pushes its screen.
func (a *Adapter) CommitNavigation(destination string) bool {
	a.mu.Lock()
	p := a.prepared
	if p == nil || p.destination != destination || a.stopped.Load() {
		a.mu.Unlock()
		return false
	}
	if p.session == nil && a.current != nil {
		a.mu.Unlock()
		return false
	}
	wasCurrent := p.session != nil && a.current == p.session
	oldSession := a.current
	a.prepared = nil
	if p.session != nil {
		a.current = p.session
		a.state.ImageEdit = nil
		a.state.ImageError = ""
		s := p.session.Snapshot()
		a.currentID = s.Note.ID
	}
	a.mu.Unlock()
	if oldSession != nil && oldSession != p.session {
		a.stopWatching(oldSession)
	}
	if p.session != nil {
		a.generation.Add(1)
		if a.searchCancel != nil {
			a.searchCancel()
		}
		a.cancelPreview()
		a.state.Busy = false
		s := p.session.Snapshot()
		a.state.ID = s.Note.ID
		a.state.Key = a.identity(s.Note.ID).String()
		a.state.Source = s.Content
		a.state.Title = s.Note.Title
		a.state.Detail = ""
		a.applySessionStatus(s)
		if !wasCurrent {
			a.watchSession(p.session)
		}
	} else {
		a.state.ID = ""
		a.state.Key = ""
		a.state.Source = ""
		a.state.Title = ""
		a.state.Revision = 0
		a.state.Sequence = 0
		a.state.Favorite = false
		a.state.State = "list"
		a.state.Error = errorText(a.initialErr)
		a.state.Detail = ""
		a.startSearch(a.state.Query, 0)
	}
	if destination == "notes-search" || destination == "notes-open-last" && p.session == nil {
		a.state.State = "list"
	}
	a.publish()
	return true
}

func (a *Adapter) watchSession(s *notes.Session) {
	ctx, cancel := context.WithCancel(a.workCtx)
	a.mu.Lock()
	if _, ok := a.watchCancels[s]; ok {
		a.mu.Unlock()
		cancel()
		return
	}
	a.watchCancels[s] = cancel
	a.mu.Unlock()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		for {
			select {
			case <-s.Changes():
				// Snapshot on delivery so queued updates cannot overwrite newer edits.
				mainthread.Start(func() {
					if a.stopped.Load() || a.current != s {
						return
					}
					previous := a.state.State
					value := s.Snapshot()
					a.applySessionStatus(value)
					a.publish()
					if a.editErr == nil && previous != string(notes.Clean) && value.State == notes.Clean {
						a.startSearch(a.state.Query, 0)
					}
				})
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (a *Adapter) stopWatching(s *notes.Session) {
	a.mu.Lock()
	cancel := a.watchCancels[s]
	delete(a.watchCancels, s)
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *Adapter) dispatch(c command) {
	if a.shutdownRunning.Load() && c.Action != "shutdown" {
		return
	}
	switch c.Action {
	case "query":
		a.state.Query = c.Query
		a.state.Offset = 0
		a.state.HasMore = false
		a.state.Busy = true
		a.state.Error = ""
		a.publish()
		a.startSearch(c.Query, 0)
	case "select", "select-open":
		if a.state.Busy || a.state.Query != a.state.AcceptedQuery || !a.visibleRow(c.ID) {
			return
		}
		a.state.Selected = c.ID
		a.state.Detail = ""
		if c.Action == "select-open" {
			a.cancelPreview()
			a.publish()
		} else {
			a.loadDetail(c.ID)
		}
	case "more":
		a.startSearch(a.state.Query, a.state.Offset)
	case "edit":
		if !a.shutdownRunning.Load() {
			a.cancelImagePreparation()
			a.edit(c.Text)
		}
	case "add-image", "paste-image", "paste":
		a.imageCommand(c)
	case "image-rejected":
		if a.state.ImageEdit != nil && a.state.ImageEdit.Operation == c.Operation {
			a.rejectImageInsertion()
		}
	case "image-applied":
		if a.state.ImageEdit != nil && a.state.ImageEdit.Operation == c.Operation {
			a.state.ImageEdit = nil
			a.imageRollbackSource = ""
			a.imageSequence = 0
		}
	case "cancel-image":
		a.cancelImagePreparation()
	case "retry":
		a.cancelImagePreparation()
		a.sessionAction("retry", false)
	case "leave":
		a.cancelImagePreparation()
		a.leave(false)
	case "hide":
		a.cancelImagePreparation()
		a.sessionAction("hide", false)
	case "duplicate":
		a.cancelImagePreparation()
		a.duplicate(c.ID)
	case "copy-markdown", "copy-plain":
		a.copy(c.Action, c.ID)
	case "pin", "unpin":
		a.favorite(c.Action == "pin", c.ID)
	case "set-alias", "remove-alias":
		a.preferenceAction(c.Action, c.ID, c.Text)
	case "shutdown":
		a.Shutdown(nil)
	}
}

func (a *Adapter) identity(id string) launchable.Identity {
	return launchable.Identity{ProviderID: "note", ItemID: id}
}

func (a *Adapter) visibleRow(id string) bool {
	for _, r := range a.state.Rows {
		if r.ID == id {
			return true
		}
	}
	return false
}

func (a *Adapter) applySessionStatus(s notes.EditorSnapshot) {
	a.state.Title = s.Note.Title
	a.state.Revision = s.Note.Revision
	a.state.Sequence = s.Sequence
	a.state.State = string(s.State)
	a.state.Error = errorText(s.Err)
	if a.editErr != nil {
		a.state.State = "save_error"
		a.state.Error = errorText(a.editErr)
	}
	a.state.Favorite = a.history != nil && a.history.Favorites().Contains(a.identity(s.Note.ID))
}

// Refresh reloads list metadata without replacing the editor's local source.
func (a *Adapter) Refresh() {
	if a.stopped.Load() {
		return
	}
	if a.state.State == "list" {
		a.startSearch(a.state.Query, 0)
	} else {
		a.publish()
	}
}

func (a *Adapter) stats() map[launchable.Identity]usage.Statistics {
	if a.history == nil {
		return nil
	}
	snap := a.history.Snapshot()
	out := make(map[launchable.Identity]usage.Statistics)
	for key, count := range snap.Counts {
		identity, err := launchable.ParseIdentity(key)
		if err != nil || identity.ProviderID != "note" {
			continue
		}
		stat := usage.Statistics{Count: count}
		if stamp, ok := snap.LastSuccess[key]; ok {
			stat.LastSuccess = sql.NullInt64{Int64: stamp, Valid: true}
		}
		out[identity] = stat
	}
	return out
}

func (a *Adapter) startSearch(query string, offset int) {
	if a.store == nil || a.stopped.Load() {
		a.state.Busy = false
		a.publish()
		return
	}
	a.cancelPreview()
	queryChanged := query != a.state.AcceptedQuery
	if a.searchCancel != nil {
		a.searchCancel()
	}
	ctx, cancel := context.WithCancel(a.workCtx)
	a.searchCancel = cancel
	gen := a.generation.Add(1)
	a.state.Busy = true
	a.state.Error = ""
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		var requests []notes.SearchRequest
		if query == "" {
			requests = []notes.SearchRequest{
				{Section: "Favorites", Limit: pageSize, Offset: offset},
				{Section: "Recent", Limit: pageSize, Offset: offset},
				{Section: "All Notes", Limit: pageSize, Offset: offset},
			}
		} else {
			requests = []notes.SearchRequest{{Query: query, Limit: pageSize, Offset: offset}}
		}
		stats := a.stats()
		next := make([]row, 0, pageSize*len(requests))
		more := false
		var err error
		for _, req := range requests {
			results, e := a.store.Search(ctx, req, stats)
			if e != nil {
				err = e
				break
			}
			section := req.Section
			if section == "" {
				section = "Search"
			}
			for _, n := range results {
				next = append(next, row{
					ID: n.ID, Title: n.Title, Key: a.identity(n.ID).String(), Section: section, Favorite: n.Favorite,
				})
			}
			if len(results) == pageSize {
				more = true
			}
		}
		if ctx.Err() != nil {
			return
		}
		mainthread.Start(func() {
			if a.stopped.Load() || gen != a.generation.Load() {
				return
			}
			if err != nil {
				a.state.Busy = false
				a.setError(err)
				return
			}
			if offset == 0 {
				oldIndex := -1
				for i, r := range a.state.Rows {
					if r.ID == a.state.Selected {
						oldIndex = i
						break
					}
				}
				selected := -1
				if !queryChanged {
					for i, r := range next {
						if r.ID == a.state.Selected {
							selected = i
							break
						}
					}
				}
				if selected < 0 && len(next) > 0 {
					selected = oldIndex
					if queryChanged {
						selected = 0
					}
					if selected < 0 {
						selected = 0
					}
					if selected >= len(next) {
						selected = len(next) - 1
					}
				}
				if selected < 0 {
					a.state.Selected = ""
				} else {
					a.state.Selected = next[selected].ID
				}
				a.state.Rows = next
			} else {
				a.state.Rows = mergeRows(a.state.Rows, next)
				if !a.visibleRow(a.state.Selected) && len(a.state.Rows) > 0 {
					a.state.Selected = a.state.Rows[0].ID
				}
			}
			a.state.AcceptedQuery = query
			a.state.Offset = offset + pageSize
			a.state.HasMore = more
			a.state.Detail = ""
			a.state.Busy = false
			selected := a.state.Selected
			a.publish()
			if selected != "" && a.visibleRow(selected) && a.state.State == "list" {
				a.loadDetail(selected)
			}
		})
	}()
}

func mergeRows(existing, incoming []row) []row {
	sections := [...]string{"Favorites", "Recent", "All Notes", "Search"}
	merged := make([]row, 0, len(existing)+len(incoming))
	for _, section := range sections {
		for _, r := range existing {
			if r.Section == section {
				merged = append(merged, r)
			}
		}
		for _, r := range incoming {
			if r.Section == section {
				merged = append(merged, r)
			}
		}
	}
	return merged
}

func (a *Adapter) cancelPreview() {
	a.previewGeneration.Add(1)
	if a.previewCancel != nil {
		a.previewCancel()
		a.previewCancel = nil
	}
	a.state.PreviewLoading = false
}

func (a *Adapter) loadDetail(id string) {
	if a.store == nil || a.state.State != "list" {
		return
	}
	a.cancelPreview()
	ctx, cancel := context.WithCancel(a.workCtx)
	a.previewCancel = cancel
	gen := a.previewGeneration.Load()
	a.state.PreviewLoading = true
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		n, err := a.store.Get(ctx, id)
		mainthread.Start(func() {
			if a.stopped.Load() || gen != a.previewGeneration.Load() || a.state.Selected != id ||
				a.state.State != "list" {
				return
			}
			a.state.PreviewLoading = false
			if err != nil {
				a.setError(err)
				return
			}
			a.state.Detail = n.Content
			a.publish()
		})
	}()
}

func (a *Adapter) edit(text string) {
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s == nil {
		return
	}
	a.state.Source = text
	if err := s.Edit(text); err != nil {
		a.editErr = err
		a.state.State = "save_error"
		a.state.Error = errorText(err)
		a.publish()
		return
	}
	a.editErr = nil
	a.applySessionStatus(s.Snapshot())
	a.publish()
}

func (a *Adapter) sessionAction(action string, discard bool) {
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s == nil {
		return
	}
	if a.editErr != nil {
		a.state.Busy = false
		a.state.State = "save_error"
		a.state.Error = errorText(a.editErr)
		a.publish()
		return
	}
	a.state.Busy = true
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		var err error
		switch action {
		case "retry":
			err = s.Flush(a.workCtx)
		case "hide":
			err = s.Hide(a.workCtx)
		}
		mainthread.Start(func() {
			if a.stopped.Load() {
				return
			}
			a.state.Busy = false
			if err != nil {
				a.setError(err)
				return
			}
			a.applySessionStatus(s.Snapshot())
			a.publish()
			a.startSearch(a.state.Query, 0)
		})
	}()
}

func (a *Adapter) leave(discard bool) {
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s == nil {
		return
	}
	a.state.Busy = true
	a.publish()
	if a.editErr != nil {
		a.workers.Add(1)
		go func() { defer a.workers.Done(); a.confirmLeave(s) }()
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := s.Close(a.workCtx, discard)
		if err != nil && !discard {
			a.confirmLeave(s)
			return
		}
		mainthread.Start(func() {
			if a.stopped.Load() {
				return
			}
			if err != nil {
				a.state.Busy = false
				a.setError(err)
				return
			}
			a.mu.Lock()
			if a.current == s {
				a.current = nil
				a.currentID = ""
			}
			delete(a.sessions, s)
			a.mu.Unlock()
			a.stopWatching(s)
			a.editErr = nil
			a.state.Busy = false
			a.state.ExitSequence++
			a.state.ID = ""
			a.state.Key = ""
			a.state.Source = ""
			a.state.Detail = ""
			a.state.State = "list"
			a.publish()
			a.startSearch(a.state.Query, 0)
		})
	}()
}

func (a *Adapter) confirmLeave(s *notes.Session) {
	if a.confirmations == nil {
		mainthread.Start(func() { a.state.Busy = false; a.setError(errors.New("save failed; keep editing or retry")) })
		return
	}
	ticket, err := a.confirmations.Submit(a.workCtx, confirmation.Request{
		Kind: confirmation.Warning, Title: "Save note changes?", Message: "The note could not be saved.",
		Information:  "Keep editing, or discard unsaved changes.",
		ConfirmLabel: "Discard Unsaved Changes", CancelLabel: "Keep Editing", Source: "notes-view",
	})
	if err != nil {
		mainthread.Start(func() { a.state.Busy = false; a.setError(err) })
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		outcome := <-ticket.Result
		if outcome != confirmation.Confirmed {
			mainthread.Start(func() { a.state.Busy = false; a.publish() })
			return
		}
		a.leaveSessionDiscard(s)
	}()
}

func (a *Adapter) leaveSessionDiscard(s *notes.Session) {
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := s.Close(a.workCtx, true)
		mainthread.Start(func() {
			if err != nil {
				a.state.Busy = false
				a.setError(err)
				return
			}
			a.mu.Lock()
			if a.current == s {
				a.current = nil
				a.currentID = ""
			}
			delete(a.sessions, s)
			a.mu.Unlock()
			a.stopWatching(s)
			a.editErr = nil
			a.state.Busy = false
			a.state.ExitSequence++
			a.state.ID = ""
			a.state.Key = ""
			a.state.Source = ""
			a.state.Detail = ""
			a.state.State = "list"
			a.publish()
			a.startSearch(a.state.Query, 0)
		})
	}()
}

func (a *Adapter) duplicate(id string) {
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s != nil {
		if a.editErr != nil {
			a.setError(a.editErr)
			return
		}
		a.state.Busy = true
		a.state.DuplicateID = ""
		a.publish()
		a.workers.Add(1)
		go func() {
			defer a.workers.Done()
			n, err := s.RecoverDuplicate(a.workCtx)
			mainthread.Start(func() {
				a.state.Busy = false
				if err != nil {
					a.setError(err)
					return
				}
				a.state.DuplicateID = n.ID
				a.publish()
			})
		}()
		return
	}
	if id == "" {
		id = a.state.Selected
	}
	if id == "" || !a.visibleRow(id) {
		return
	}
	if a.store == nil {
		a.setError(errors.New("cannot use Notes because data storage did not open"))
		return
	}
	a.state.Busy = true
	a.state.DuplicateID = ""
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		source, err := a.store.Get(a.workCtx, id)
		var duplicate notes.Note
		if err == nil {
			duplicate, err = a.store.Duplicate(a.workCtx, id, source.Revision)
		}
		mainthread.Start(func() {
			a.state.Busy = false
			if err != nil {
				a.setError(err)
				return
			}
			a.state.DuplicateID = duplicate.ID
			a.publish()
		})
	}()
}

func (a *Adapter) copy(action, id string) {
	if id == "" {
		id = a.state.ID
	}
	if id == a.state.ID && a.current != nil {
		a.copyText(action, a.state.Source)
		return
	}
	if a.store == nil {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		n, err := a.store.Get(a.workCtx, id)
		mainthread.Start(func() {
			if err != nil {
				a.setError(err)
				return
			}
			a.copyText(action, n.Content)
		})
	}()
}

func (a *Adapter) copyText(action, text string) {
	if action == "copy-plain" {
		doc := markdown.Analyze(text)
		if doc.Error != nil {
			a.setError(doc.Error)
			return
		}
		text = doc.PlainText
	}
	attachment := action == "copy-markdown" && strings.Contains(text, "attachment://")
	qt.QGuiApplication_Clipboard().SetText(text)
	if attachment && a.publisher != nil {
		a.publisher.Create(notifications.Message{
			Source: "notes", Severity: notifications.Info, Title: "Markdown copied",
			Message: "App-local attachments may not work outside runix.",
		})
	}
}

func (a *Adapter) favorite(pinned bool, id string) {
	action := "unpin"
	if pinned {
		action = "pin"
	}
	a.preferenceAction(action, id, "")
}

func (a *Adapter) preferenceAction(action, id, text string) {
	if a.history == nil {
		a.setError(errors.New("preferences for Notes are unavailable"))
		return
	}
	if id == "" {
		id = a.state.Selected
	}
	if id == "" {
		id = a.state.ID
	}
	if id == "" {
		a.setError(errors.New("choose a note first"))
		return
	}
	identity := a.identity(id)
	a.state.Busy = true
	a.state.Error = ""
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		var operation uint64
		var err error
		switch action {
		case "pin":
			operation, err = a.history.SetFavorite(identity, true)
		case "unpin":
			operation, err = a.history.SetFavorite(identity, false)
		case "set-alias":
			operation, err = a.history.SetAlias(identity, text)
		case "remove-alias":
			operation, err = a.history.RemoveAlias(identity)
		}
		if err == nil {
			err = a.waitPreference(operation, strings.Contains(action, "alias"))
		}
		mainthread.Start(func() {
			if a.stopped.Load() {
				return
			}
			a.state.Busy = false
			if err != nil {
				a.setError(err)
				return
			}
			a.state.Error = ""
			if a.state.State == "list" {
				a.startSearch(a.state.Query, 0)
			} else {
				a.mu.Lock()
				session := a.current
				a.mu.Unlock()
				if session != nil {
					a.applySessionStatus(session.Snapshot())
				}
				a.publish()
			}
		})
	}()
}

func (a *Adapter) waitPreference(id uint64, alias bool) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		var pending bool
		var operationID uint64
		var err error
		if alias {
			op := a.history.Aliases().Operation()
			pending, operationID, err = op.Pending, op.ID, op.Err
		} else {
			op := a.history.Favorites().Operation()
			pending, operationID, err = op.Pending, op.ID, op.Err
		}
		if operationID == id && !pending {
			return err
		}
		if operationID > id {
			return errors.New("preference operation was replaced before completion")
		}
		select {
		case <-a.workCtx.Done():
			return a.workCtx.Err()
		case <-timer.C:
			return errors.New("preference change did not finish in time")
		case <-ticker.C:
		}
	}
}

// Shutdown asynchronously flushes and stops every editor; callback is GUI-thread delivered.
func (a *Adapter) Shutdown(callback func(bool)) {
	if a.stopped.Load() {
		if callback != nil {
			callback(a.shutdownOK.Load())
		}
		return
	}
	if !a.shutdownRunning.CompareAndSwap(false, true) {
		if callback != nil {
			callback(false)
		}
		return
	}
	a.cancelImagePreparation()
	if a.imageDialog != nil && a.imageDialog.IsVisible() {
		a.imageDialog.Reject()
	}
	a.state.Busy = true
	a.publish()
	a.mu.Lock()
	current := a.current
	a.mu.Unlock()
	editErr := a.editErr
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		a.prepareMu.Lock()
		defer a.prepareMu.Unlock()
		a.mu.Lock()
		sessions := make([]*notes.Session, 0, len(a.sessions))
		for session := range a.sessions {
			sessions = append(sessions, session)
		}
		a.mu.Unlock()
		ok := true
		discarded := make([]*notes.Session, 0)
		for _, session := range sessions {
			var flushErr error
			if session == current && editErr != nil {
				flushErr = editErr
			} else {
				flushErr = session.Flush(a.workCtx)
			}
			if flushErr != nil {
				if !a.confirmDiscard(a.workCtx, "Quit with unsaved Notes?", "A note could not be saved.") {
					ok = false
					break
				}
				if closeErr := session.Close(a.workCtx, true); closeErr != nil {
					ok = false
					break
				}
				a.mu.Lock()
				delete(a.sessions, session)
				a.mu.Unlock()
				discarded = append(discarded, session)
				a.stopWatching(session)
			}
		}
		if ok && a.store != nil {
			if err := a.store.Editors().Shutdown(a.workCtx); err != nil {
				ok = false
			}
		}
		a.shutdownOK.Store(ok)
		mainthread.Start(func() {
			a.shutdownRunning.Store(false)
			if ok {
				a.state.QuitSequence++
				a.publish()
			} else {
				for _, session := range discarded {
					a.mu.Lock()
					if a.current == session {
						a.current = nil
						a.currentID = ""
						a.editErr = nil
						a.state.ID = ""
						a.state.Key = ""
						a.state.Source = ""
						a.state.Detail = ""
						a.state.State = "list"
						a.state.ExitSequence++
					}
					a.mu.Unlock()
				}
				a.state.Busy = false
				a.publish()
			}
			if callback != nil {
				callback(ok)
			}
		})
	}()
}

func (a *Adapter) confirmDiscard(ctx context.Context, title, message string) bool {
	if a.confirmations == nil {
		if a.publisher != nil {
			a.publisher.Create(notifications.Message{
				Source: "notes", Severity: notifications.Warning, Title: "Notes are still open",
				Message: "A note could not be saved. Keep editing and try again.",
			})
		}
		return false
	}
	ticket, err := a.confirmations.Submit(ctx, confirmation.Request{
		Kind: confirmation.Warning, Title: title, Message: message,
		Information:  "Cancel to keep runix open, or confirm to discard unsaved changes.",
		ConfirmLabel: "Discard Unsaved Changes", CancelLabel: "Keep Editing", Source: "notes-shutdown",
	})
	if err != nil {
		if a.publisher != nil {
			a.publisher.Create(notifications.Message{
				Source: "notes", Severity: notifications.Warning, Title: "Notes are still open",
				Message: "A note could not be saved. Keep editing and try again.",
			})
		}
		return false
	}
	return <-ticket.Result == confirmation.Confirmed
}

// Stop cancels work and joins workers after successful shutdown or when no editor is live.
// Call on the GUI thread before engine teardown.
func (a *Adapter) Stop() {
	a.mu.Lock()
	live := len(a.sessions) != 0
	a.mu.Unlock()
	if live && !a.shutdownOK.Load() {
		return
	}
	a.stopOnce.Do(func() { a.stopped.Store(true); a.cancel() })
	a.stopImages()
	a.workers.Wait()
}

// Delete releases the model after its QML consumers have been destroyed.
func (a *Adapter) Delete() {
	a.Stop()
	if !a.stopped.Load() {
		return
	}
	runtime.SetFinalizer(a.model, nil)
	if a.imageDialog != nil {
		a.imageDialog.Delete()
		a.imageDialog = nil
	}
	a.model.Delete()
}
