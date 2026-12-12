package product

import (
	"context"
	"encoding/json"
	"runtime"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/ui/searchview"
	"runix/internal/usage"
)

type rankingResetCommand struct {
	Action     string `json:"action"`
	ID         string `json:"id"`
	Generation uint64 `json:"generation"`
	Operation  uint64 `json:"operation"`
}

type rankingResetAdapter struct {
	model         *qt.QAbstractListModel
	history       *usage.Session
	results       *searchview.Adapter
	catalog       func() *launchable.Catalog
	publisher     notifications.Publisher
	confirmations *confirmation.Service
	previous      *usage.RankingResetSnapshot
	preserveID    string
	mu            sync.Mutex
}

func installRankingReset(engine *qml.QQmlApplicationEngine, history *usage.Session,
	results *searchview.Adapter, catalog func() *launchable.Catalog,
	publisher notifications.Publisher, confirmations *confirmation.Service,
) *rankingResetAdapter {
	a := &rankingResetAdapter{
		model: qt.NewQAbstractListModel2(engine.QObject), history: history, results: results,
		catalog: catalog, publisher: publisher, confirmations: confirmations,
		previous: history.RankingReset(),
	}
	const snapshotRole = int(qt.UserRole) + 1
	const commandRole = snapshotRole + 1
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		snapshot := history.RankingReset()
		op := snapshot.Operation()
		value := struct {
			Known     bool   `json:"known"`
			Pending   bool   `json:"pending"`
			Operation uint64 `json:"operation"`
			Revision  uint64 `json:"revision"`
			Error     string `json:"error,omitempty"`
		}{Known: snapshot.Known(), Pending: op.Pending, Operation: op.ID, Revision: snapshot.Revision()}
		if op.Err != nil {
			value.Error = "Search ranking was not reset. Try again."
		}
		encoded, _ := json.Marshal(value)
		return qt.NewQVariant14(string(encoded))
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var command rankingResetCommand
		if json.Unmarshal([]byte(value.ToString()), &command) != nil {
			return false
		}
		return a.set(command)
	})
	engine.RootContext().SetContextProperty("rankingResetState", a.model.QObject)
	return a
}

func (a *rankingResetAdapter) set(command rankingResetCommand) bool {
	snapshot := a.history.RankingReset()
	op := snapshot.Operation()
	if !snapshot.Known() || op.Pending || op.ID != command.Operation {
		return false
	}
	if command.Action == "reset-all" {
		return a.confirmReset(command.Operation, launchable.Identity{}, command.ID, "")
	}
	if command.Action != "" || command.ID == "" {
		return false
	}
	displayed, ok := a.results.CaptureTarget(command.ID, command.Generation)
	if !ok {
		return false
	}
	record, target, ok := a.catalog().Lookup(command.ID)
	if !ok || target.Generation != displayed.CatalogGeneration ||
		target.Identity.ProviderID != "desktop" && target.Identity.ProviderID != "shortcut" &&
			target.Identity.ProviderID != "runix" && target.Identity.ProviderID != "note" {
		return false
	}
	return a.confirmReset(command.Operation, target.Identity, command.ID, record.Title)
}

func (a *rankingResetAdapter) confirmReset(
	operation uint64, identity launchable.Identity, selectedID, title string,
) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	snapshot := a.history.RankingReset()
	if !snapshot.Known() || snapshot.Operation().Pending || snapshot.Operation().ID != operation {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	message := "This clears learned search ranking for all items."
	if identity.Valid() {
		message = "This clears learned search ranking for “" + title + "”."
	}
	message += " Favorites, aliases and launch history will remain."
	ticket, err := a.confirmations.Submit(ctx, confirmation.Request{
		Kind: confirmation.Destructive, Title: "Reset search ranking?", Message: message,
		ConfirmLabel: "Reset ranking", CancelLabel: "Cancel", Icon: confirmation.DeleteIcon,
		Source: "search-ranking-reset", InitialAction: confirmation.CancelAction,
	})
	if err != nil {
		cancel()
		a.notifyFailure(err)
		return false
	}
	go func() {
		defer cancel()
		select {
		case outcome := <-ticket.Result:
			if outcome != confirmation.Confirmed {
				return
			}
			current := a.history.RankingReset()
			if !current.Known() || current.Operation().Pending || current.Operation().ID != operation {
				return
			}
			a.mu.Lock()
			a.preserveID = selectedID
			a.mu.Unlock()
			if _, resetErr := a.history.ResetRanking(identity); resetErr != nil {
				a.mu.Lock()
				a.preserveID = ""
				a.mu.Unlock()
				a.notifyFailure(resetErr)
			}
		case <-ctx.Done():
		}
	}()
	return true
}

func (a *rankingResetAdapter) notifyFailure(err error) {
	a.publisher.Create(notifications.Message{
		Source: "search-ranking-reset", Group: "operation", Severity: notifications.Error,
		Title: "Could not reset search ranking", Message: "Search ranking was not changed. Try again.",
		SessionDetails: err.Error(),
	})
}

// refresh publishes committed state and reveals a selected item only after a successful commit.
func (a *rankingResetAdapter) refresh() bool {
	current := a.history.RankingReset()
	previous := a.previous
	a.previous = current
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
	op := current.Operation()
	prior := previous.Operation()
	if current.Known() && !op.Pending && op.ID != 0 && (prior.Pending || op.ID != prior.ID) {
		if op.Err != nil {
			a.notifyFailure(op.Err)
			return false
		}
		selectionID := op.Identity.String()
		a.mu.Lock()
		if a.preserveID != "" {
			selectionID = a.preserveID
			a.preserveID = ""
		}
		a.mu.Unlock()
		a.results.RefreshPreferences(selectionID)
		a.publisher.Create(notifications.Message{
			Source: "search-ranking-reset", Group: "operation", Severity: notifications.Success,
			Title: "Search ranking reset", Message: "Favorites, aliases and launch history were kept.",
		})
		return true
	}
	return false
}
