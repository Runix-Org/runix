// Package product composes the application launcher without laboratory fixtures.
package product

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"runtime"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/activation"
	"runix/internal/appearance"
	"runix/internal/appsettings"
	"runix/internal/calculator"
	"runix/internal/calculatormanual"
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
	"runix/internal/runixcommands"
	"runix/internal/secretstorage"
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
	"runix/internal/ui/qmlasset"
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

//go:embed Main.qml.gz
var documentGzip string

var document = qmlasset.MustDecode("Main.qml", documentGzip)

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
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := context.WithCancel(context.Background())
	life := productLifetime{cancel: cancel}
	defer life.close()
	notificationService, stopNotifications := startNotifications()
	notificationService.SetVisible(!options.StartHidden)
	life.afterEngine.add(stopNotifications)
	desktopNotifications := notificationdesktop.Start(notificationService)
	life.services.add(desktopNotifications.Stop)
	confirmationService := confirmation.New()
	life.afterEngine.add(confirmationService.Close)
	stopWindowRules, rulesErr := desktopintegration.StartWindowRules(ctx, options.WindowControl, func(err error) {
		notificationService.Create(notifications.Message{
			Source: "window-rules", Group: "apply", Severity: notifications.Error,
			Title: "Could not apply window rules", SessionDetails: err.Error(),
		})
	})
	if rulesErr != nil {
		return rulesErr
	}
	life.services.add(stopWindowRules)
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
		life.afterEngine.add(func() { _ = storage.Close(context.Background()) })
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
	life.afterEngine.add(displayFormat.Close)
	secrets, secretsErr := secretstorage.New(storage.Durable)
	if secretsErr != nil {
		return fmt.Errorf("load secret storage settings: %w", secretsErr)
	}
	life.services.add(secrets.Close)
	networkManager, networkErr := networksettings.New(storage.Durable, secrets)
	if networkErr != nil {
		notificationService.Create(notifications.Message{
			Source: "proxy", Group: "settings", Severity: notifications.Error,
			Title: "Could not load proxy settings", SessionDetails: networkErr.Error(),
		})
	}
	life.services.add(networkManager.Close)
	translationService, translationErr := translation.NewService(storage.Durable, networkManager)
	if translationErr != nil {
		return fmt.Errorf("load translation settings: %w", translationErr)
	}
	life.services.add(translationService.Close)
	calculatorRuntime := calculator.Shared()
	life.services.add(calculatorRuntime.Close)
	if formatErr := configureCalculatorFormatting(calculatorRuntime, displayFormat); formatErr != nil {
		return fmt.Errorf("configure calculator formatting: %w", formatErr)
	}
	var calculatorUI *calculatorView
	var currencyDelivery atomic.Bool
	geometry := newGeometryState(options.WindowControl, notificationService)
	life.adapters.add(geometry.close)
	settingsGeometry := newSettingsGeometryState(options.WindowControl, notificationService)
	life.adapters.add(settingsGeometry.close)
	geometry.scale = options.Scale.EffectivePercent / 100
	settingsGeometry.scale = geometry.scale
	restoreLogging := installLogging()
	life.afterEngine.add(restoreLogging)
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
	life.afterEngine.add(app.Delete)
	qt.QCoreApplication_SetApplicationName("runix")
	branding.InstallApplicationIcon()
	qt.QGuiApplication_SetDesktopFileName("runix")
	qt.QGuiApplication_SetQuitOnLastWindowClosed(false)
	currencyService := startCurrencyService(calculatorRuntime, storage.Durable, storage.Operational,
		networkManager.Client(), networkManager.WaitReady, notificationService,
		func(revision uint64) {
			mainthread.Start(func() {
				if !life.stopped && calculatorUI != nil {
					calculatorUI.currencyCommitted(revision)
				}
			})
		}, func() {
			if currencyDelivery.Swap(true) {
				return
			}
			mainthread.Start(func() {
				currencyDelivery.Store(false)
				if !life.stopped && calculatorUI != nil {
					calculatorUI.currencyChanged()
				}
			})
		})
	if currencyService != nil {
		life.services.add(currencyService.Close)
	}
	engine := qml.NewQQmlApplicationEngine()
	life.engine = engine
	geometry.install(engine)
	settingsGeometry.install(engine)
	life.adapters.add(installScale(engine, options.Scale, notificationService))
	life.adapters.add(installContentLanguage(
		engine, contentPolicy, options.RestartContentLanguage, notificationService,
	))
	life.adapters.add(installFormattingLocale(
		engine, formattingPolicy, localeCatalog, options.RestartFormattingLocale, notificationService,
	))
	numberLocale := qt.NewQVariant14(formattingPolicy.Effective().Numeric)
	engine.RootContext().SetContextProperty2("runixNumberLocale", numberLocale)
	numberLocale.Delete()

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
	life.adapters.add(trayColorUI.Stop)
	stateEnv := usage.Environment{StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME")}
	preferenceStore := storage.Preferences
	preferenceErr := storage.PreferenceError
	themeCatalog, themeCatalogErr := theme.Bundled()
	if themeCatalogErr != nil {
		return fmt.Errorf("load theme catalog: %w", themeCatalogErr)
	}
	themeEnv := appearance.Environment{
		DataHome:  os.Getenv("XDG_DATA_HOME"),
		StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME"),
	}
	appearance, appearanceErr := appearanceview.Install(engine, themeEnv, themeCatalog, data)
	if appearanceErr != nil {
		return appearanceErr
	}
	life.adapters.add(appearance.Stop)
	life.afterEngine.add(appearance.Delete)
	appearance.SetNotifications(notificationService)
	if controlsErr := shared.Install(engine); controlsErr != nil {
		return controlsErr
	}
	notificationUI, notificationErr := notificationview.Install(engine, notificationService, displayFormat)
	if notificationErr != nil {
		return notificationErr
	}
	life.adapters.add(notificationUI.Stop)
	if componentErr := installProductComponents(engine); componentErr != nil {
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
			if !life.stopped && notesUI != nil {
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
		runixcommands.NewProvider(shortcutProvider),
		shortcutProvider,
		noteProvider,
	)
	if registryErr != nil {
		return registryErr
	}
	life.adapters.add(registry.Close)
	state := newCatalogState()
	life.afterEngine.add(state.model.Delete)
	delivery := &catalogDelivery{
		state: state, notifications: notificationService, stopped: life.isStopped,
		calculatorIntent: calculatorSearchIntent(calculatorRuntime),
	}
	history = usage.NewSession(stateEnv, func(context.Context) (usage.PreferenceStorage, error) {
		return preferenceStore, preferenceErr
	}, delivery.onHistoryChanged)
	life.services.add(history.Close)
	delivery.history = history
	delivery.capture(nil) // The registry has not started yet.
	engine.RootContext().SetContextProperty("catalogState", state.model.QObject)
	maintenanceHost := &dataEditorHost{engine: engine}
	iconSource := icons.New(nil, nil)
	for _, icon := range []struct{ property, name string }{
		{"shortcutFormIcon", "runix-shortcut"},
		{"searchScreenIcon", "runix-search"},
		{"applicationsScreenIcon", "runix-applications"},
		{"commandsScreenIcon", "runix-commands"},
		{"settingsScreenIcon", "runix-settings"},
		{"historyScreenIcon", "runix-notifications"},
		{"translateScreenIcon", "runix-translate"},
		{"notesScreenIcon", "runix-note"},
	} {
		value := qt.NewQVariant14(iconSource.URL(icon.name, ""))
		engine.RootContext().SetContextProperty2(icon.property, value)
		value.Delete()
	}
	results, err := searchview.Install(engine, delivery.find, delivery.activate, iconSource)
	if err != nil {
		return err
	}
	delivery.results = results
	results.SetSessionScopeHandler(delivery.selectScope)
	life.adapters.add(results.Stop)
	life.afterEngine.add(results.Delete)
	applicationPreview := installApplicationPreview(
		engine, results, registry.Catalog, desktopProvider, iconSource, notificationService,
	)
	life.adapters.add(applicationPreview.stop)
	if err = windowpolicy.Install(engine); err != nil {
		return err
	}
	if err = windowpolicy.InstallSettings(engine); err != nil {
		return err
	}
	if err = installSettingsHost(engine); err != nil {
		return err
	}
	lifecycle, err := launcher.Install(
		engine, options.WindowControl, options.StartHidden || options.InitialOperation != "",
	)
	if err != nil {
		return err
	}
	life.launcher = lifecycle
	lifecycle.SetPrepareShow(geometry.prepare)
	stopInputGuard := installInputGuard(app)
	defer stopInputGuard()
	confirmationUI, err := installConfirmations(app, engine, confirmationService)
	if err != nil {
		return err
	}
	life.adapters.add(confirmationUI.stopPresentation)
	historyUI, err := historyview.Install(engine, notificationService, confirmationService, displayFormat)
	if err != nil {
		return err
	}
	life.adapters.add(historyUI.Stop)
	translationUI, err := translationview.Install(engine, translationService, notificationService)
	if err != nil {
		return err
	}
	life.adapters.add(translationUI.Stop)
	life.afterEngine.add(translationUI.Delete)
	translatorSettingsUI, err := translationsettings.Install(engine, translationService, networkManager)
	if err != nil {
		return err
	}
	life.adapters.add(translatorSettingsUI.Stop)
	life.afterEngine.add(translatorSettingsUI.Delete)
	calculatorUI = installCalculatorView(engine, calculatorRuntime, currencyService, notificationService)
	life.adapters.add(calculatorUI.stop)
	life.afterEngine.add(calculatorUI.delete)
	networkUI := installNetworkSettings(engine, networkManager, secrets, notificationService)
	life.adapters.add(networkUI.stop)
	life.afterEngine.add(networkUI.delete)
	launches := installLaunch(engine, results, lifecycle, registry, notificationService)
	applicationPreview.operations.launches = launches
	applicationPreview.operations.reveal = desktop.NewFileRevealer(os.Environ()).Reveal
	life.admission.add(launches.stop)
	delivery.launches = launches
	notesUI, err = notesview.Install(
		engine, noteStore, notesErr, history, notificationService, confirmationService, storage.State,
	)
	if err != nil {
		return err
	}
	life.adapters.add(notesUI.Stop)
	life.afterEngine.add(notesUI.Delete)
	life.admission.add(startNotesRetention(noteStore, storage.State))
	coordinator, maintenanceStop, maintenanceErr := installDataMaintenance(app, data, noteStore, maintenanceHost)
	life.admission.add(maintenanceStop)
	if maintenanceErr != nil {
		fmt.Fprintf(os.Stderr, "Could not start DATA maintenance: %s\n", maintenanceErr)
	}
	storageUI, err := storagesettings.Install(engine, coordinator, maintenanceErr, confirmationService)
	if err != nil {
		return err
	}
	storageUI.SetNotifications(notificationService)
	life.admission.add(storageUI.Stop)
	life.afterEngine.add(storageUI.Delete)
	navigation := &navigationAdapter{
		stopped: life.isStopped, notes: notesUI, history: history, catalog: registry.Catalog,
		groups: shortcutProvider,
	}
	navigation.ctx, navigation.cancel = context.WithCancel(ctx)
	navigation.lifecycle, navigation.launches = lifecycle, launches
	navigation.decisions = confirmationService
	life.adapters.add(navigation.stop)
	launches.prepareNavigation = navigation.prepareNotes
	launches.finishNavigation = navigation.finishNotes
	stopQuitGuard := installNotesQuitGuard(app, notesUI, lifecycle)
	defer stopQuitGuard()
	favorites := installFavorites(engine, history, results, registry.Catalog)
	aliases := installAliases(engine, history, results, registry.Catalog, iconSource)
	life.adapters.add(aliases.stop)
	shortcutCopy := installShortcutCopy(engine, shortcutProvider, results, registry.Catalog, notificationService)
	life.adapters.add(shortcutCopy.stop)
	delivery.favorites, delivery.aliases = favorites, aliases
	aliases.editingPaused = func() bool { return maintenanceHost.paused }
	favorites.editingPaused = aliases.editingPaused
	aliases.confirmation = confirmationService
	aliases.confirmationChanged = confirmationUI.refresh
	delivery.rankingReset = installRankingReset(
		engine, history, results, registry.Catalog, notificationService, confirmationService,
	)
	hiddenShortcutStartup := options.StartHidden && options.InitialOperation == ""
	var shortcutSetup *shortcutAdapter
	shortcutSetup = installShortcuts(ctx, app, engine, storage.Durable, hiddenShortcutStartup,
		func(assignment hotkeysettings.Assignment, context hotkeysettings.ActivationContext, current func() bool) {
			if !life.stopped {
				shortcutSetup.dispatchActivation(lifecycle, launches, registry, assignment, context, current)
			}
		}, notificationService, confirmationService, registry.Catalog)
	life.adapters.add(func() { shortcutSetup.stop(app) })
	delivery.shortcuts = shortcutSetup
	browserPreferences = installBrowserSettings(engine, desktopProvider.Browsers(), notificationService,
		preferenceStore, preferenceErr)
	life.adapters.add(browserPreferences.stop)
	delivery.browserPreferences = browserPreferences
	browserPreferences.editingPaused = aliases.editingPaused
	calculatorUI.help = &manualHelp{
		server: &calculatormanual.Server{}, browsers: desktopProvider.Browsers(),
		preference: browserPreferences.preference, publisher: notificationService,
	}
	themeHelp := &manualHelp{
		server: &thememanual.Server{}, browsers: desktopProvider.Browsers(),
		preference: browserPreferences.preference, publisher: notificationService,
		topic: "Theme", source: "appearance",
		retryMessage:    "Click Theme help again to retry.",
		settingsMessage: "Check Default browser in General Settings, then click Theme help again to retry.",
	}
	appearance.SetHelpOpener(themeHelp.open)
	life.adapters.add(themeHelp.stop)
	shortcutForm := installShortcutForm(engine, shortcutProvider, desktopProvider.Browsers(),
		defaultBrowserID, func() bool { return browserPreferences.preference != nil },
		results, registry.Catalog, notificationService, confirmationService)
	life.adapters.add(shortcutForm.stop)
	shortcutForm.confirmationChanged = confirmationUI.refresh
	shortcutForm.editingPaused = aliases.editingPaused
	groupForm := installGroupForm(engine, shortcutProvider, confirmationService)
	navigation.groupForm = groupForm
	life.adapters.add(groupForm.stop)
	groupForm.confirmation = confirmationService
	groupForm.confirmationChanged = confirmationUI.refresh
	groupForm.editingPaused = aliases.editingPaused
	groupManagement := installGroupManagement(engine, shortcutProvider)
	life.adapters.add(groupManagement.stop)
	groupForm.management = groupManagement
	groupDeletion := &groupDeletionAdapter{
		management: groupManagement, decisions: confirmationService, history: history,
		hotkeys: shortcutSetup, publisher: notificationService, paused: aliases.editingPaused,
		changed: confirmationUI.refresh,
		current: func(instance string) bool {
			return navigation.evaluate(fmt.Sprintf("String(currentScreen.id) === %q", instance))
		},
	}
	groupManagement.deletion = groupDeletion
	navigation.deletion = groupDeletion
	maintenanceHost.pending = func() bool {
		return life.stopped || browserPreferences.saving ||
			history.Aliases().Operation().Pending || history.Favorites().Operation().Pending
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
		confirmationService, notificationService, &delivery.input)
	if err != nil {
		return err
	}
	life.admission.add(debugCleanup)
	navigation.root = root
	navigation.shortcuts, navigation.aliases = shortcutForm, aliases
	launches.itemAdmission = navigation.itemHotkeyAllowed
	launches.setNavigationHandler(navigation.command)
	lifecycle.SetNavigationHandler(navigation.settingsRoute)
	life.admission.add(startDesktopActions(desktopNotifications, notificationUI,
		lifecycle, engine, root, life.isStopped))
	if options.InitialOperation != "" {
		if queueErr := lifecycle.Enqueue(options.InitialOperation); queueErr != nil {
			return queueErr
		}
	}
	socketCleanup, err := activation.Listen(options.ActivationSocket, handleActivationRequest(lifecycle))
	if err != nil {
		return err
	}
	life.admission.add(socketCleanup)
	trayRegistration = tray.NewProduct(lifecycle.Request, trayColorUI.Color())
	life.admission.add(trayRegistration.Close)
	err = registry.Start(ctx, delivery.onRegistryUpdate)
	app.OnAboutToQuit(life.stop)
	if err != nil {
		return err
	}
	if code := qt.QApplication_Exec(); code != 0 {
		return fmt.Errorf("UI event loop exited with code %d", code)
	}
	return nil
}
