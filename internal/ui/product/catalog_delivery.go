package product

import (
	"context"
	"fmt"
	"maps"
	"os"
	"sync"
	"sync/atomic"

	"github.com/mappu/miqt/qt6/mainthread"
	"runix/internal/calculator"
	"runix/internal/launchable"
	"runix/internal/notifications"
	"runix/internal/search"
	"runix/internal/ui/searchview"
	"runix/internal/usage"
)

// The registry worker reports every diagnostic transition. Only GUI refreshes
// may coalesce. mu pairs a catalog revision with its pending visual changes
// and serializes selection submission with publication of the next revision.
type catalogDelivery struct {
	catalog            atomic.Pointer[launchable.Catalog]
	input              atomic.Pointer[catalogSearch]
	scope              atomic.Value
	inputChanged       chan struct{}
	mu                 sync.Mutex
	scheduled          bool
	pendingCatalog     bool
	pendingIcons       bool
	activeDiagnostics  map[string]string
	historyScheduled   atomic.Bool
	history            *usage.Session
	state              *catalogState
	notifications      *notifications.Service
	browserPreferences *browserSettings
	launches           *launchAdapter
	results            *searchview.Adapter
	shortcuts          *shortcutAdapter
	favorites          *favoriteAdapter
	aliases            *aliasAdapter
	rankingReset       *rankingResetAdapter
	calculatorIntent   func(context.Context, string) bool
	stopped            func() bool
	previousUsage      *usage.Snapshot
	lastHistoryWarning string
}

func calculatorSearchIntent(runtime *calculator.Runtime) func(context.Context, string) bool {
	return func(ctx context.Context, query string) bool {
		result := runtime.EvaluateQuery(ctx, query)
		syntax := result.Syntax
		return syntax.Operation || syntax.Function || syntax.Conversion || syntax.Vector ||
			syntax.Incomplete || syntax.Repaired || syntax.Currency
	}
}

func (d *catalogDelivery) capture(catalog *launchable.Catalog) *catalogSearch {
	input := newCatalogSearch(catalog, d.history.Snapshot(), d.history.Favorites(), d.input.Load())
	input.learning = d.history.QueryPreferences()
	input.calculatorIntent = d.calculatorIntent
	d.mu.Lock()
	d.input.Store(input)
	if d.inputChanged != nil {
		close(d.inputChanged)
	}
	d.inputChanged = make(chan struct{})
	d.mu.Unlock()
	return input
}

func (d *catalogDelivery) selectScope(scope launchable.Scope) {
	d.scope.Store(scope)
	d.refreshState()
}

func (d *catalogDelivery) currentScope() launchable.Scope {
	if scope, ok := d.scope.Load().(launchable.Scope); ok {
		return scope
	}
	return launchable.ScopeAll
}

func (d *catalogDelivery) refreshState() {
	catalog := d.catalog.Load()
	scope := d.currentScope()
	d.state.catalog = catalog
	d.state.loading = catalog.ScopeLoading(scope)
	d.state.unavailable = catalog.ScopeUnavailable(scope)
	d.state.refresh()
}

func (d *catalogDelivery) find(ctx context.Context, query string) []search.Record {
	scope := d.currentScope()
	empty := search.DefaultPolicy().Normalize(query) == ""
	for {
		d.mu.Lock()
		input, changed := d.input.Load(), d.inputChanged
		d.mu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		if !empty || !input.catalog.ScopeLoading(scope) && !input.history.Loading {
			return input.findScoped(ctx, query, scope)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
		}
	}
}

func (d *catalogDelivery) activate(captured searchview.Activation) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.launches.controller.SetCatalog(d.catalog.Load())
	identity := launchable.Identity{ProviderID: captured.Record.ProviderID, ItemID: captured.Record.DisplayID}
	if !d.catalog.Load().Eligible(captured.Scope, identity) {
		return
	}
	d.launches.controller.Submit(captured.Record.ID, captured.Record.CatalogGeneration,
		rootSearchQuery(captured, d.history))
}

// onRegistryUpdate logs every diagnostic transition and queues a coalesced GUI projection update.
func (d *catalogDelivery) onRegistryUpdate(update launchable.Update) {
	current := update.Catalog
	diagnostics := current.Diagnostics()
	var nextDiagnostics map[string]string
	if len(diagnostics) != 0 {
		nextDiagnostics = make(map[string]string, len(diagnostics))
	}
	for _, diagnostic := range diagnostics {
		key := fmt.Sprintf("%q:%q:%q:%q", diagnostic.ProviderID, diagnostic.Code, diagnostic.Path, diagnostic.ID)
		details := fmt.Sprintf("Provider: %s\nCode: %s\nPath: %s\nID: %s\n%s",
			diagnostic.ProviderID, diagnostic.Code, diagnostic.Path, diagnostic.ID, diagnostic.Message)
		nextDiagnostics[key] = details
		if d.activeDiagnostics[key] != details {
			fmt.Fprintf(os.Stderr, "%s/%s: %s [%s]: %s\n",
				diagnostic.ProviderID, diagnostic.Code, diagnostic.Path, diagnostic.ID, diagnostic.Message)
			d.notifications.Create(notifications.Message{
				Source: diagnostic.ProviderID, Group: diagnostic.Code, Code: diagnostic.Code,
				Severity: notifications.Warning, Title: "A provider reported an issue", SessionDetails: details,
			})
		}
	}
	d.activeDiagnostics = nextDiagnostics
	d.mu.Lock()
	previous := d.catalog.Load()
	d.catalog.Store(current)
	catalogChanged := previous == nil || current.Generation() != previous.Generation()
	if current == previous && len(update.InvalidatedIcons) == 0 {
		d.mu.Unlock()
		return
	}
	d.pendingCatalog = d.pendingCatalog || catalogChanged
	d.pendingIcons = d.pendingIcons || len(update.InvalidatedIcons) != 0
	if d.scheduled {
		d.mu.Unlock()
		return
	}
	d.scheduled = true
	d.mu.Unlock()
	mainthread.Start(d.flushCatalog)
}

func (d *catalogDelivery) flushCatalog() {
	d.mu.Lock()
	current := d.catalog.Load()
	catalogChanged, iconsChanged := d.pendingCatalog, d.pendingIcons
	d.pendingCatalog, d.pendingIcons, d.scheduled = false, false, false
	d.mu.Unlock()
	if d.stopped() || current == nil {
		return
	}
	d.refreshState()
	d.launches.controller.SetCatalog(current)
	d.browserPreferences.refresh()
	d.capture(current)
	if d.aliases != nil {
		d.aliases.catalogChanged()
	}
	if d.shortcuts != nil && catalogChanged {
		d.shortcuts.publish()
		select {
		case d.shortcuts.catalogUpdates <- struct{}{}:
		default:
		}
	}
	if catalogChanged {
		if !d.results.PruneIneligible(current) {
			d.results.RefreshCatalog(iconsChanged)
		} else if iconsChanged {
			d.results.RefreshIcons()
		}
	} else if iconsChanged {
		d.results.RefreshIcons()
	}
}

// onHistoryChanged coalesces preference notifications while preserving projection ordering.
func (d *catalogDelivery) onHistoryChanged() {
	if d.historyScheduled.Swap(true) {
		return
	}
	mainthread.Start(func() {
		d.historyScheduled.Store(false)
		if d.stopped() {
			return
		}
		previousInput := d.input.Load()
		currentInput := d.capture(d.catalog.Load())
		currentUsage := currentInput.history
		warning := currentUsage.Warning
		if warning != d.lastHistoryWarning {
			d.lastHistoryWarning = warning
			if warning != "" {
				d.notifications.Create(notifications.Message{
					Source: "usage", Group: "history", Severity: notifications.Warning,
					Title: "Could not load or save launcher state", SessionDetails: warning,
				})
			}
		}
		d.state.refresh()
		usageChanged := d.previousUsage == nil || !maps.Equal(d.previousUsage.Counts, currentUsage.Counts) ||
			!maps.Equal(d.previousUsage.LastSuccess, currentUsage.LastSuccess) ||
			!maps.Equal(d.previousUsage.Frecency, currentUsage.Frecency)
		d.previousUsage = currentUsage
		aliasesChanged := previousInput == nil || previousInput.aliasSource != currentInput.aliasSource
		learningChanged := previousInput == nil ||
			learningCommittedChange(previousInput.learning, currentInput.learning)
		preferencesChanged := d.favorites != nil && d.favorites.refresh()
		aliasChanged := d.aliases != nil && d.aliases.refresh()
		rankingResetChanged := d.rankingReset != nil && d.rankingReset.refresh()
		launchBusy := d.launches != nil && d.launches.value.Busy
		if d.results != nil && (usageChanged || aliasesChanged || learningChanged) &&
			!preferencesChanged && !aliasChanged && !rankingResetChanged && !launchBusy {
			d.results.RefreshCatalog(false)
		}
	})
}
