// Package product composes the application launcher without laboratory fixtures.
package product

import (
	"context"
	_ "embed"
	"fmt"
	"maps"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/activation"
	"runix/internal/appearance"
	"runix/internal/appsettings"
	"runix/internal/calculator"
	"runix/internal/calculatormanual"
	"runix/internal/commands"
	"runix/internal/confirmation"
	"runix/internal/contentlanguage"
	"runix/internal/desktop"
	"runix/internal/desktopintegration"
	"runix/internal/formattinglocale"
	"runix/internal/hotkeysettings"
	"runix/internal/launchable"
	"runix/internal/networksettings"
	"runix/internal/notes"
	"runix/internal/notificationdesktop"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/runixcommands"
	"runix/internal/search"
	"runix/internal/settingsnavigation"
	"runix/internal/shortcuts"
	"runix/internal/theme"
	"runix/internal/thememanual"
	"runix/internal/translation"
	"runix/internal/traycolor"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/branding"
	"runix/internal/ui/historyview"
	"runix/internal/ui/icons"
	"runix/internal/ui/launcher"
	"runix/internal/ui/localeformat"
	"runix/internal/ui/notesview"
	"runix/internal/ui/notificationview"
	"runix/internal/ui/searchview"
	"runix/internal/ui/shared"
	"runix/internal/ui/storagesettings"
	"runix/internal/ui/translationsettings"
	"runix/internal/ui/translationview"
	"runix/internal/ui/tray"
	"runix/internal/ui/traycolorview"
	"runix/internal/ui/windowpolicy"
	"runix/internal/usage"
)

//go:embed Main.qml
var document []byte

// Options contains the product's explicit window and activation integrations.
type Options struct {
	DebugOptions
	Storage                 *appsettings.Session
	ActivationSocket        string
	StartHidden             bool
	WindowControl           bool
	InitialOperation        string
	Scale                   ScaleOptions
	RestartContentLanguage  func() error
	RestartFormattingLocale func() error
}

// Run owns the GUI thread and startup scan until explicit Quit or native close.
func Run(args []string, options Options) error {
	formattingEnvironment := formattinglocale.CaptureEnvironment()
	if options.ActivationSocket == "" {
		return fmt.Errorf("an activation socket is required")
	}
	notificationService, stopNotifications := startNotifications()
	notificationService.SetVisible(!options.StartHidden)
	defer stopNotifications()
	desktopNotifications := notificationdesktop.Start(notificationService)
	defer desktopNotifications.Stop()
	confirmationService := confirmation.New()
	defer confirmationService.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopWindowRules, rulesErr := desktopintegration.StartWindowRules(ctx, options.WindowControl, func(err error) {
		notificationService.Create(notifications.Message{
			Source: "window-rules", Group: "apply", Severity: notifications.Error,
			Title: "Could not apply window rules", SessionDetails: err.Error(),
		})
	})
	if rulesErr != nil {
		return rulesErr
	}
	defer stopWindowRules()
	configRoot, configErr := os.UserConfigDir()
	if configErr != nil {
		return fmt.Errorf("find translation settings: %w", configErr)
	}
	storage := options.Storage
	if storage == nil {
		var err error
		storage, err = appsettings.Open(ctx, appsettings.Environment{
			DataHome:  os.Getenv("XDG_DATA_HOME"),
			StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME"),
		})
		if err != nil {
			return err
		}
		defer func() { _ = storage.Close(context.Background()) }()
	}
	if storage.SettingsError != nil {
		notificationService.Create(notifications.Message{
			Source: "settings", Group: "storage", Severity: notifications.Error,
			Title: "Could not load all settings", SessionDetails: storage.SettingsError.Error(),
		})
	}
	contentPolicy := contentlanguage.New(storage.Durable)
	localeCatalog := localeformat.Catalog()
	formattingPolicy := formattinglocale.New(storage.Durable, localeCatalog, formattingEnvironment)
	displayFormat := localeformat.New(formattingPolicy.Effective())
	defer displayFormat.Close()
	networkManager, networkErr := networksettings.New(storage.Durable)
	if networkErr != nil {
		notificationService.Create(notifications.Message{
			Source: "proxy", Group: "settings", Severity: notifications.Error,
			Title: "Could not load proxy settings", SessionDetails: networkErr.Error(),
		})
	}
	defer networkManager.Close()
	translationService, translationErr := translation.NewService(preferences.New(configRoot), networkManager)
	if translationErr != nil {
		return fmt.Errorf("load translation settings: %w", translationErr)
	}
	defer translationService.Close()
	calculatorRuntime := calculator.Shared()
	defer calculatorRuntime.Close()
	if formatErr := configureCalculatorFormatting(calculatorRuntime, displayFormat); formatErr != nil {
		return fmt.Errorf("configure calculator formatting: %w", formatErr)
	}
	var calculatorUI *calculatorView
	var themeHelp *manualHelp
	stopped := false
	var currencyDelivery atomic.Bool
	geometry := newGeometryState(options.WindowControl, notificationService)
	defer geometry.close()
	settingsGeometry := newSettingsGeometryState(options.WindowControl, notificationService)
	defer settingsGeometry.close()
	geometry.scale = options.Scale.EffectivePercent / 100
	settingsGeometry.scale = geometry.scale
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restoreLogging := installLogging()
	defer restoreLogging()
	// Unspecified channel sizes can select RGB565 and visibly quantize theme gradients.
	surfaceFormat := qt.QSurfaceFormat_DefaultFormat()
	runtime.SetFinalizer(surfaceFormat, nil)
	surfaceFormat.SetRedBufferSize(8)
	surfaceFormat.SetGreenBufferSize(8)
	surfaceFormat.SetBlueBufferSize(8)
	surfaceFormat.SetAlphaBufferSize(8)
	qt.QSurfaceFormat_SetDefaultFormat(surfaceFormat)
	surfaceFormat.Delete()
	app := qt.NewQApplication(args)
	defer func() {
		geometry.close()
		settingsGeometry.close()
		app.Delete()
	}()
	qt.QCoreApplication_SetApplicationName("runix")
	branding.InstallApplicationIcon()
	qt.QGuiApplication_SetDesktopFileName("runix")
	qt.QGuiApplication_SetQuitOnLastWindowClosed(false)
	currencyService := startCurrencyService(calculatorRuntime, storage.Durable, storage.Operational,
		networkManager.Client(), notificationService,
		func(revision uint64) {
			mainthread.Start(func() {
				if !stopped && calculatorUI != nil {
					calculatorUI.currencyCommitted(revision)
				}
			})
		}, func() {
			if currencyDelivery.Swap(true) {
				return
			}
			mainthread.Start(func() {
				currencyDelivery.Store(false)
				if !stopped && calculatorUI != nil {
					calculatorUI.currencyChanged()
				}
			})
		})
	if currencyService != nil {
		defer currencyService.Close()
	}
	engine := qml.NewQQmlApplicationEngine()
	stopScale := func() {}
	stopAppearance := func() {}
	stopContentLanguage := func() {}
	stopFormattingLocale := func() {}
	deleteEngine := func() {
		stopScale()
		stopContentLanguage()
		stopFormattingLocale()
		stopAppearance()
		desktopNotifications.Stop()
		engine.Delete()
	}
	geometry.install(engine)
	settingsGeometry.install(engine)
	stopScale = installScale(engine, options.Scale, notificationService)
	stopContentLanguage = installContentLanguage(
		engine, contentPolicy, options.RestartContentLanguage, notificationService,
	)
	stopFormattingLocale = installFormattingLocale(
		engine, formattingPolicy, localeCatalog, options.RestartFormattingLocale, notificationService,
	)
	numberLocale := qt.NewQVariant14(formattingPolicy.Effective().Numeric)
	engine.RootContext().SetContextProperty2("runixNumberLocale", numberLocale)
	numberLocale.Delete()

	var catalog atomic.Pointer[launchable.Catalog]
	var deliveryMu sync.Mutex
	deliveryScheduled := false
	pendingCatalog := false
	pendingIcons := false
	var browserPreferences *browserSettings
	var history *usage.Session
	desktopConfig := desktop.ReadCatalogConfig(os.Getenv)
	desktopConfig.Environment.ContentLanguage = contentPolicy.Snapshot().Effective
	desktopProvider := desktop.NewProvider(desktopConfig, os.Environ())
	defaultBrowserID := func() string {
		if browserPreferences == nil || browserPreferences.preference == nil {
			return ""
		}
		return browserPreferences.preference.ID()
	}
	data := storage.Data
	var trayStore *traycolor.Store
	if data != nil {
		trayStore = traycolor.NewStore(data)
	}
	var trayRegistration *tray.Registration
	trayColorUI := traycolorview.Install(engine, trayStore, notificationService, func(color string) {
		if trayRegistration != nil {
			trayRegistration.SetColor(color)
		}
	})
	defer trayColorUI.Stop()
	stateEnv := usage.Environment{StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME")}
	preferenceStore := storage.Preferences
	preferenceErr := storage.PreferenceError
	themeCatalog, themeCatalogErr := theme.Bundled()
	if themeCatalogErr != nil {
		deleteEngine()
		return fmt.Errorf("load theme catalog: %w", themeCatalogErr)
	}
	themeEnv := appearance.Environment{
		DataHome:  os.Getenv("XDG_DATA_HOME"),
		StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME"),
	}
	appearance, appearanceErr := appearanceview.Install(engine, themeEnv, themeCatalog, data)
	if appearanceErr != nil {
		deleteEngine()
		return appearanceErr
	}
	stopAppearance = appearance.Stop
	defer appearance.Delete()
	appearance.SetNotifications(notificationService)
	if controlsErr := shared.Install(engine); controlsErr != nil {
		deleteEngine()
		return controlsErr
	}
	notificationUI, notificationErr := notificationview.Install(engine, notificationService, displayFormat)
	if notificationErr != nil {
		deleteEngine()
		return notificationErr
	}
	notificationUIStopped := false
	stopNotificationUI := func() {
		if !notificationUIStopped {
			notificationUIStopped = true
			notificationUI.Stop()
		}
	}
	defer stopNotificationUI()
	if componentErr := installProductComponents(engine); componentErr != nil {
		stopNotificationUI()
		deleteEngine()
		return componentErr
	}
	var noteProvider *notes.Provider
	var notesUI *notesview.Adapter
	noteStore, notesErr := notes.Open(ctx, data, func(change notes.Change) {
		if noteProvider != nil {
			if change.Kind == "purge" && history != nil {
				history.RefreshPreferences()
			}
			if refreshErr := noteProvider.Refresh(); refreshErr != nil {
				fmt.Fprintf(os.Stderr, "Could not refresh notes: %s\n", refreshErr)
			}
		}
		mainthread.Start(func() {
			if !stopped && notesUI != nil {
				notesUI.Refresh()
			}
		})
	})
	noteProvider = notes.NewProvider(noteStore, notesErr)
	shortcutProvider := shortcuts.NewProvider(data, nil,
		desktopProvider.Browsers(), defaultBrowserID, func(id launchable.Identity) {
			if _, forgetErr := history.ForgetQueryPreferences(id); forgetErr != nil {
				fmt.Fprintf(os.Stderr, "Could not forget shortcut query preferences: %s\n", forgetErr)
			}
		})
	registry, registryErr := launchable.NewRegistry(
		desktopProvider,
		runixcommands.NewProvider(),
		shortcutProvider,
		noteProvider,
	)
	if registryErr != nil {
		cancel()
		stopNotificationUI()
		deleteEngine()
		return registryErr
	}
	defer registry.Close()
	state := newCatalogState()
	lastHistoryWarning := ""
	activeDiagnostics := make(map[string]string)
	var results *searchview.Adapter
	var launches *launchAdapter
	var historyDeliveryMu sync.Mutex
	historyDeliveryScheduled := false
	var favorites *favoriteAdapter
	var aliases *aliasAdapter
	var rankingReset *rankingResetAdapter
	var previousUsage *usage.Snapshot
	var searchInput atomic.Pointer[catalogSearch]
	homeReady := make(chan struct{})
	homeStartupComplete := false
	captureSearch := func() {
		input := newCatalogSearch(catalog.Load(), history.Snapshot(), history.Favorites(), searchInput.Load())
		input.learning = history.QueryPreferences()
		input.calculatorIntent = func(ctx context.Context, query string) bool {
			result := calculatorRuntime.EvaluateQuery(ctx, query)
			syntax := result.Syntax
			return syntax.Operation || syntax.Function || syntax.Conversion || syntax.Vector ||
				syntax.Incomplete || syntax.Repaired || syntax.Currency
		}
		searchInput.Store(input)
		// Do not accept a partial home projection as the initial keyboard target/viewport.
		if !homeStartupComplete && !input.catalog.Loading() && !input.history.Loading {
			homeStartupComplete = true
			close(homeReady)
		}
	}
	history = usage.NewSession(stateEnv, func(context.Context) (usage.PreferenceStorage, error) {
		return preferenceStore, preferenceErr
	}, func() {
		historyDeliveryMu.Lock()
		if historyDeliveryScheduled {
			historyDeliveryMu.Unlock()
			return
		}
		historyDeliveryScheduled = true
		historyDeliveryMu.Unlock()
		mainthread.Start(func() {
			historyDeliveryMu.Lock()
			historyDeliveryScheduled = false
			historyDeliveryMu.Unlock()
			if stopped {
				return
			}
			warning := history.Snapshot().Warning
			if warning != lastHistoryWarning {
				lastHistoryWarning = warning
				if warning != "" {
					notificationService.Create(notifications.Message{
						Source: "usage", Group: "history", Severity: notifications.Warning,
						Title: "Could not load or save launcher state", SessionDetails: warning,
					})
				}
			}
			state.refresh()
			currentUsage := history.Snapshot()
			usageChanged := previousUsage == nil || !maps.Equal(previousUsage.Counts, currentUsage.Counts) ||
				!maps.Equal(previousUsage.LastSuccess, currentUsage.LastSuccess) ||
				!maps.Equal(previousUsage.Frecency, currentUsage.Frecency)
			previousUsage = currentUsage
			previousInput := searchInput.Load()
			captureSearch()
			aliasesChanged := previousInput == nil || previousInput.aliasSource != searchInput.Load().aliasSource
			learningChanged := previousInput == nil ||
				learningCommittedChange(previousInput.learning, searchInput.Load().learning)
			preferencesChanged := favorites != nil && favorites.refresh()
			aliasChanged := aliases != nil && aliases.refresh()
			rankingResetChanged := rankingReset != nil && rankingReset.refresh()
			launchBusy := launches != nil && launches.value.Busy
			if results != nil && (usageChanged || aliasesChanged || learningChanged) &&
				!preferencesChanged && !aliasChanged && !rankingResetChanged && !launchBusy {
				results.RefreshCatalog(false)
			}
		})
	})
	defer history.Close()
	captureSearch()
	engine.RootContext().SetContextProperty("catalogState", state.model.QObject)
	find := func(queryContext context.Context, query string) []search.Record {
		if search.DefaultPolicy().Normalize(query) == "" {
			select {
			case <-queryContext.Done():
				return nil
			case <-homeReady:
			}
		}
		select {
		case <-queryContext.Done():
			return nil
		default:
		}
		return searchInput.Load().find(queryContext, query)
	}
	var shortcutSetup *shortcutAdapter
	var shortcutForm *shortcutFormAdapter
	var networkUI *networkSettings
	var confirmationUI *confirmationAdapter
	var historyUI *historyview.Adapter
	var translationUI *translationview.Adapter
	var translatorSettingsUI *translationsettings.Adapter
	var storageUI *storagesettings.Adapter
	maintenanceHost := &dataEditorHost{engine: engine}
	iconSource := icons.New(nil, nil)
	formIcon := qt.NewQVariant14(iconSource.URL("runix-shortcut", ""))
	engine.RootContext().SetContextProperty2("shortcutFormIcon", formIcon)
	formIcon.Delete()
	for _, icon := range []struct{ property, name string }{
		{"searchScreenIcon", "runix-search"},
		{"settingsScreenIcon", "runix-settings"},
		{"historyScreenIcon", "runix-notifications"},
		{"translateScreenIcon", "runix-translate"},
		{"notesScreenIcon", "runix-note"},
	} {
		value := qt.NewQVariant14(iconSource.URL(icon.name, ""))
		engine.RootContext().SetContextProperty2(icon.property, value)
		value.Delete()
	}
	results, err := searchview.Install(engine, find, func(captured searchview.Activation) {
		deliveryMu.Lock()
		defer deliveryMu.Unlock()
		launches.controller.SetCatalog(catalog.Load())
		launches.controller.Submit(captured.Record.ID, captured.Record.CatalogGeneration,
			rootSearchQuery(captured, history))
	}, iconSource)
	if err != nil {
		cancel()
		stopNotificationUI()
		deleteEngine()
		state.model.Delete()
		return err
	}
	stopDesktopActions := func() {}
	stopSocket := func() {}
	stopDebug := func() {}
	stopTray := func() {}
	stopThemeHelp := func() {}
	stopNotesRetention := func() {}
	stopDataMaintenance := func() {}
	var lifecycle *launcher.Adapter
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		if storageUI != nil {
			storageUI.Stop()
		}
		stopDataMaintenance()
		stopNotesRetention()
		if launches != nil {
			launches.stop()
		}
		if notesUI != nil {
			notesUI.Stop()
		}
		if translationUI != nil {
			translationUI.Stop()
		}
		if translatorSettingsUI != nil {
			translatorSettingsUI.Stop()
		}
		translationService.Close()
		stopAppearance()
		stopThemeHelp()
		stopScale()
		stopContentLanguage()
		stopFormattingLocale()
		if networkUI != nil {
			networkUI.stop()
		}
		if currencyService != nil {
			currencyService.Close()
		}
		if calculatorUI != nil {
			calculatorUI.stop()
		}
		networkManager.Close()
		calculatorRuntime.Close()
		geometry.close()
		settingsGeometry.close()
		if historyUI != nil {
			historyUI.Stop()
		}
		if confirmationUI != nil {
			confirmationUI.stopPresentation()
		}
		stopDesktopActions()
		desktopNotifications.Stop()
		stopDebug()
		trayColorUI.Stop()
		stopNotificationUI()
		stopTray()
		stopWindowRules()
		cancel()
		if shortcutForm != nil {
			shortcutForm.stop()
		}
		if aliases != nil {
			aliases.stop()
		}
		if registry != nil {
			registry.Close()
		}
		if browserPreferences != nil {
			browserPreferences.stop()
		}
		if shortcutSetup != nil {
			shortcutSetup.stop(app)
		}
		stopSocket()
		if lifecycle != nil {
			lifecycle.Stop()
		}
		history.Close()
		results.Stop()
		qt.QCoreApplication_SendPostedEvents2(nil, int(qt.QEvent__MetaCall))
	}
	defer func() {
		stop()
		engine.Delete()
		results.Delete()
		if notesUI != nil {
			notesUI.Delete()
		}
		if calculatorUI != nil {
			calculatorUI.delete()
		}
		if networkUI != nil {
			networkUI.delete()
		}
		if translationUI != nil {
			translationUI.Delete()
		}
		if translatorSettingsUI != nil {
			translatorSettingsUI.Delete()
		}
		if storageUI != nil {
			storageUI.Delete()
		}
		state.model.Delete()
	}()
	if err = windowpolicy.Install(engine); err != nil {
		return err
	}
	if err = windowpolicy.InstallSettings(engine); err != nil {
		return err
	}
	if err = installSettingsHost(engine); err != nil {
		return err
	}
	lifecycle, err = launcher.Install(
		engine, options.WindowControl, options.StartHidden || options.InitialOperation != "",
	)
	if err != nil {
		return err
	}
	lifecycle.SetPrepareShow(geometry.prepare)
	stopInputGuard := installInputGuard(app)
	defer stopInputGuard()
	confirmationUI, err = installConfirmations(app, engine, confirmationService)
	if err != nil {
		return err
	}
	historyUI, err = historyview.Install(engine, notificationService, confirmationService, displayFormat)
	if err != nil {
		return err
	}
	translationUI, err = translationview.Install(engine, translationService, notificationService)
	if err != nil {
		return err
	}
	translatorSettingsUI, err = translationsettings.Install(engine, translationService, networkManager)
	if err != nil {
		return err
	}
	calculatorUI = installCalculatorView(engine, calculatorRuntime, currencyService, notificationService, displayFormat)
	networkUI = installNetworkSettings(engine, networkManager, notificationService)
	launches = installLaunch(engine, results, lifecycle, registry, notificationService)
	notesUI, err = notesview.Install(
		engine, noteStore, notesErr, history, notificationService, confirmationService, storage.State,
	)
	if err != nil {
		return err
	}
	stopNotesRetention = startNotesRetention(noteStore, storage.State)
	coordinator, maintenanceStop, maintenanceErr := installDataMaintenance(app, data, noteStore, maintenanceHost)
	stopDataMaintenance = maintenanceStop
	if maintenanceErr != nil {
		fmt.Fprintf(os.Stderr, "Could not start DATA maintenance: %s\n", maintenanceErr)
	}
	storageUI, err = storagesettings.Install(engine, coordinator, maintenanceErr, confirmationService)
	if err != nil {
		return err
	}
	launches.prepareNavigation = func(ctx context.Context, destination string) error {
		if strings.HasPrefix(destination, "notes-") || strings.HasPrefix(destination, "note:") {
			return notesUI.Prepare(ctx, destination)
		}
		return nil
	}
	launches.finishNavigation = func() { notesUI.CancelPrepared("") }
	stopQuitGuard := installNotesQuitGuard(app, notesUI, lifecycle)
	defer stopQuitGuard()
	favorites = installFavorites(engine, history, results, registry.Catalog)
	aliases = installAliases(engine, history, results, registry.Catalog, iconSource)
	aliases.editingPaused = func() bool { return maintenanceHost.paused }
	favorites.editingPaused = aliases.editingPaused
	aliases.confirmation = confirmationService
	aliases.confirmationChanged = confirmationUI.refresh
	rankingReset = installRankingReset(
		engine, history, results, registry.Catalog, notificationService, confirmationService,
	)
	hiddenShortcutStartup := options.StartHidden && options.InitialOperation == ""
	shortcutSetup = installShortcuts(ctx, app, engine, storage.Durable, hiddenShortcutStartup,
		func(assignment hotkeysettings.Assignment, context hotkeysettings.ActivationContext, current func() bool) {
			if stopped || shortcutSetup.recording || shortcutSetup.draining || !current() {
				return
			}
			activation := shortcutSetup.native.PrepareActivation(context, "runix")
			if assignment.Action == "command" {
				if !launches.requestCommandHotkey(lifecycle, registry, assignment, current,
					func(destination string, valid func() bool) {
						window := "runix-policy-window"
						if destination == "settings" {
							window = "runix-settings-window"
						}
						activation.ActivateWindow(window, valid)
					}) {
					activation.Cancel()
				}
				return
			}
			if assignment.Action != "toggle" || assignment.ValidateTarget() != nil {
				activation.Cancel()
				return
			}
			if !lifecycle.RequestGuarded("toggle", current, func(show bool) {
				if show {
					activation.ActivateWindow("runix-policy-window", current)
				} else {
					activation.Cancel()
				}
			}) {
				activation.Cancel()
			}
		}, notificationService, confirmationService, registry.Catalog)
	browserPreferences = installBrowserSettings(engine, desktopProvider.Browsers(), notificationService,
		preferenceStore, preferenceErr)
	browserPreferences.editingPaused = aliases.editingPaused
	calculatorUI.help = &manualHelp{
		server: &calculatormanual.Server{}, browsers: desktopProvider.Browsers(),
		preference: browserPreferences.preference, publisher: notificationService,
	}
	themeHelp = &manualHelp{
		server: &thememanual.Server{}, browsers: desktopProvider.Browsers(),
		preference: browserPreferences.preference, publisher: notificationService,
		topic: "Theme", source: "appearance",
		retryMessage:    "Click Theme help again to retry.",
		settingsMessage: "Check Default browser in General Settings, then click Theme help again to retry.",
	}
	appearance.SetHelpOpener(themeHelp.open)
	stopThemeHelp = themeHelp.stop
	shortcutForm = installShortcutForm(engine, shortcutProvider, desktopProvider.Browsers(),
		defaultBrowserID, func() bool { return browserPreferences.preference != nil },
		notificationService, confirmationService)
	shortcutForm.confirmationChanged = confirmationUI.refresh
	shortcutForm.editingPaused = aliases.editingPaused
	maintenanceHost.pending = func() bool {
		return stopped || browserPreferences.saving ||
			history.Aliases().Operation().Pending || history.Favorites().Operation().Pending
	}
	shortcutForm.capture = func(id string, generation uint64) (shortcuts.Shortcut, error) {
		displayed, ok := results.CaptureTarget(id, generation)
		if !ok {
			return shortcuts.Shortcut{}, fmt.Errorf("shortcut selection is stale")
		}
		current := registry.Catalog()
		record, target, ok := current.Lookup(id)
		if !ok || record.CatalogGeneration != displayed.CatalogGeneration || target.Identity.ProviderID != "shortcut" {
			return shortcuts.Shortcut{}, fmt.Errorf("shortcut selection changed; select it again")
		}
		return shortcutForm.recapture(id)
	}
	shortcutForm.recapture = func(id string) (shortcuts.Shortcut, error) {
		_, target, ok := registry.Catalog().Lookup(id)
		if !ok || target.Identity.ProviderID != "shortcut" {
			return shortcuts.Shortcut{}, fmt.Errorf("shortcut changed or was deleted")
		}
		return shortcutProvider.Capture(target.Identity.ItemID, target.Generation)
	}
	browserPreferences.changed = shortcutForm.refresh
	lifecycle.SetErrorHandler(func(err error) {
		notificationService.Create(notifications.Message{
			Source: "lifecycle", Group: "window-control", Severity: notifications.Error,
			Title: "Could not control the window", SessionDetails: err.Error(),
		})
	})
	launches.controller.SetAcceptanceRevision(history.NextLearningRevision)
	launches.controller.SetSuccessHandler(history.Success)
	url := qt.NewQUrl3("qrc:/runix/product/Main.qml")
	defer url.Delete()
	engine.LoadData2(document, url)
	if len(engine.RootObjects()) == 0 {
		return fmt.Errorf("load launcher QML: no root object; see Qt errors above")
	}
	root := engine.RootObjects()[0]
	maintenanceHost.root = root
	debugCleanup, err := installDebug(engine, root, options.DebugOptions,
		confirmationService, notificationService, &searchInput)
	if err != nil {
		return err
	}
	stopDebug = debugCleanup
	launches.setNavigationHandler(func(destination string) bool {
		navigation := ""
		if strings.HasPrefix(destination, "notes-") || strings.HasPrefix(destination, "note:") {
			guardDestination := destination
			if destination == "notes-open-last" && notesUI.PreparedID() == "" {
				guardDestination = "notes-search"
			}
			guard := qml.NewQQmlExpression2(engine.RootContext(), root,
				fmt.Sprintf("canOpenNotesFromCommand(%q)", guardDestination))
			allowed := guard.Evaluate()
			runtime.SetFinalizer(allowed, nil)
			canOpen := !guard.HasError() && allowed.ToBool()
			allowed.Delete()
			guard.Delete()
			if !canOpen {
				return false
			}
			notesType := "notes-list"
			if notesUI.PreparedID() != "" {
				notesType = "notes-editor"
			}
			navigation = fmt.Sprintf("openPreparedNotes(%q, %q)", notesType, notesUI.PreparedID())
		}
		switch destination {
		case "settings":
			navigation = "openSettingsFromCommand()"
		case "create-shortcut":
			navigation = "openShortcutFormFromCommand()"
		case "notifications-history":
			navigation = "openNotificationsHistoryFromCommand()"
		case "translate":
			navigation = "openTranslateFromCommand()"
		default:
			if navigation == "" {
				return false
			}
		}
		if stopped {
			return false
		}
		expression := qml.NewQQmlExpression2(engine.RootContext(), root, navigation)
		defer expression.Delete()
		value := expression.Evaluate()
		runtime.SetFinalizer(value, nil)
		defer value.Delete()
		if expression.HasError() {
			qmlError := expression.Error()
			runtime.SetFinalizer(qmlError, nil)
			defer qmlError.Delete()
			fmt.Fprintf(os.Stderr, "internal command navigation failed: %s\n", qmlError.ToString())
			return false
		}
		opened := value.ToBool()
		if opened && (strings.HasPrefix(destination, "notes-") || strings.HasPrefix(destination, "note:")) &&
			!notesUI.CommitNavigation(destination) {
			rollback := qml.NewQQmlExpression2(engine.RootContext(), root, "popScreen(currentScreen.id)")
			result := rollback.Evaluate()
			runtime.SetFinalizer(result, nil)
			result.Delete()
			rollback.Delete()
			return false
		}
		if opened && destination == "notes-open-last" {
			id := (launchable.Identity{ProviderID: "note", ItemID: notesUI.CurrentID()}).String()
			if _, target, ok := registry.Catalog().Lookup(id); ok {
				history.Success(launchable.Activation{Target: target, Query: launchable.QueryContext{
					EventRevision: history.NextLearningRevision(),
				}})
			}
		}
		return opened
	})
	lifecycle.SetNavigationHandler(func(section string) bool {
		if stopped {
			return false
		}
		if _, routeErr := settingsnavigation.ParseDestination(section); routeErr != nil {
			return false
		}
		expression := qml.NewQQmlExpression2(engine.RootContext(), root,
			fmt.Sprintf("requestSettingsRoute(%q)", section))
		defer expression.Delete()
		value := expression.Evaluate()
		runtime.SetFinalizer(value, nil)
		defer value.Delete()
		return !expression.HasError() && value.ToBool()
	})
	stopDesktopActions = startDesktopActions(desktopNotifications, notificationUI,
		lifecycle, engine, root, func() bool { return stopped })
	if options.InitialOperation != "" {
		if queueErr := lifecycle.Enqueue(options.InitialOperation); queueErr != nil {
			return queueErr
		}
	}
	socketCleanup, err := activation.Listen(options.ActivationSocket, func(
		requestContext context.Context, request commands.Request,
	) (func(), error) {
		if contextErr := requestContext.Err(); contextErr != nil {
			return nil, contextErr
		}
		operation, resolveErr := commands.Resolve(request)
		if resolveErr != nil {
			return nil, resolveErr
		}
		if operation == "noop" {
			return func() {}, nil
		}
		return lifecycle.EnqueueAfterReply(operation)
	})
	if err != nil {
		return err
	}
	stopSocket = socketCleanup
	trayRegistration = tray.NewProduct(lifecycle.Request, trayColorUI.Color())
	stopTray = trayRegistration.Close
	err = registry.Start(ctx, func(update launchable.Update) {
		previous := catalog.Load()
		current := update.Catalog
		// Registry callbacks are serial; event delivery must not be coalesced with visual refreshes.
		nextDiagnostics := make(map[string]string)
		for _, diagnostic := range current.Diagnostics() {
			key := fmt.Sprintf("%q:%q:%q:%q",
				diagnostic.ProviderID, diagnostic.Code, diagnostic.Path, diagnostic.ID)
			details := fmt.Sprintf("Provider: %s\nCode: %s\nPath: %s\nID: %s\n%s",
				diagnostic.ProviderID, diagnostic.Code, diagnostic.Path, diagnostic.ID, diagnostic.Message)
			nextDiagnostics[key] = details
			if activeDiagnostics[key] != details {
				fmt.Fprintf(os.Stderr, "%s/%s: %s [%s]: %s\n",
					diagnostic.ProviderID, diagnostic.Code, diagnostic.Path, diagnostic.ID, diagnostic.Message)
				notificationService.Create(notifications.Message{
					Source: diagnostic.ProviderID, Group: diagnostic.Code, Code: diagnostic.Code,
					Severity: notifications.Warning, Title: "A provider reported an issue", SessionDetails: details,
				})
			}
		}
		activeDiagnostics = nextDiagnostics
		deliveryMu.Lock()
		catalog.Store(current)
		catalogChanged := previous == nil || current.Generation() != previous.Generation()
		if current == previous && len(update.InvalidatedIcons) == 0 {
			deliveryMu.Unlock()
			return
		}
		pendingCatalog = pendingCatalog || catalogChanged
		pendingIcons = pendingIcons || len(update.InvalidatedIcons) != 0
		if deliveryScheduled {
			deliveryMu.Unlock()
			return
		}
		deliveryScheduled = true
		deliveryMu.Unlock()
		mainthread.Start(func() {
			deliveryMu.Lock()
			catalogChanged := pendingCatalog
			iconsChanged := pendingIcons
			pendingCatalog = false
			pendingIcons = false
			deliveryScheduled = false
			deliveryMu.Unlock()
			if stopped {
				return
			}
			current := catalog.Load()
			if current == nil {
				return
			}
			state.loading = current.Loading()
			launches.controller.SetCatalog(current)
			browserPreferences.refresh()
			captureSearch()
			if aliases != nil {
				aliases.catalogChanged()
			}
			if shortcutSetup != nil && catalogChanged {
				shortcutSetup.publish()
			}
			if catalogChanged {
				results.RefreshCatalog(iconsChanged)
			} else if iconsChanged {
				results.RefreshIcons()
			}
			state.refresh()
		})
	})
	app.OnAboutToQuit(stop)
	if err != nil {
		return err
	}
	if code := qt.QApplication_Exec(); code != 0 {
		return fmt.Errorf("UI event loop exited with code %d", code)
	}
	return nil
}
