// Package product composes the application launcher without laboratory fixtures.
package product

import (
	"context"
	_ "embed"
	"fmt"
	"maps"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/activation"
	"runix/internal/calculator"
	"runix/internal/commands"
	"runix/internal/confirmation"
	"runix/internal/contentlanguage"
	"runix/internal/desktop"
	"runix/internal/desktopintegration"
	"runix/internal/formattinglocale"
	"runix/internal/launchable"
	"runix/internal/networksettings"
	"runix/internal/notificationdesktop"
	"runix/internal/notifications"
	"runix/internal/preferences"
	"runix/internal/runixcommands"
	"runix/internal/search"
	"runix/internal/settingsnavigation"
	"runix/internal/shortcuts"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/historyview"
	"runix/internal/ui/icons"
	"runix/internal/ui/launcher"
	"runix/internal/ui/localeformat"
	"runix/internal/ui/notificationview"
	"runix/internal/ui/searchview"
	"runix/internal/ui/shared"
	"runix/internal/ui/tray"
	"runix/internal/ui/windowpolicy"
	"runix/internal/usage"
)

//go:embed Main.qml
var document []byte

//go:embed AppearanceSettings.qml
var appearanceDocument []byte

//go:embed BrowserSettings.qml
var browserDocument []byte

//go:embed CalculatorSettings.qml
var calculatorSettingsDocument []byte

//go:embed NetworkSettings.qml
var networkSettingsDocument []byte

//go:embed ShortcutForm.qml
var shortcutFormDocument []byte

//go:embed AliasForm.qml
var aliasFormDocument []byte

// Options contains the product's explicit window and activation integrations.
type Options struct {
	DebugOptions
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
		return fmt.Errorf("find network settings: %w", configErr)
	}
	contentPolicy := contentlanguage.New(configRoot)
	localeCatalog := localeformat.Catalog()
	formattingPolicy := formattinglocale.New(configRoot, localeCatalog, formattingEnvironment)
	displayFormat := localeformat.New(formattingPolicy.Effective())
	defer displayFormat.Close()
	networkManager, networkErr := networksettings.New(preferences.New(configRoot))
	if networkErr != nil {
		notificationService.Create(notifications.Message{
			Source: "proxy", Group: "settings", Severity: notifications.Error,
			Title: "Could not load proxy settings", SessionDetails: networkErr.Error(),
		})
	}
	defer networkManager.Close()
	calculatorRuntime := calculator.Shared()
	defer calculatorRuntime.Close()
	if formatErr := configureCalculatorFormatting(calculatorRuntime, displayFormat); formatErr != nil {
		return fmt.Errorf("configure calculator formatting: %w", formatErr)
	}
	var calculatorUI *calculatorView
	stopped := false
	var currencyDelivery atomic.Bool
	geometry := newGeometryState(options.WindowControl, notificationService)
	defer geometry.close()
	settingsGeometry := newSettingsGeometryState(options.WindowControl, notificationService)
	defer settingsGeometry.close()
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
	qt.QSurfaceFormat_SetDefaultFormat(surfaceFormat)
	surfaceFormat.Delete()
	app := qt.NewQApplication(args)
	defer func() {
		geometry.close()
		settingsGeometry.close()
		app.Delete()
	}()
	qt.QCoreApplication_SetApplicationName("runix")
	qt.QGuiApplication_SetDesktopFileName("runix")
	qt.QGuiApplication_SetQuitOnLastWindowClosed(false)
	currencyService := startCurrencyService(calculatorRuntime, networkManager.Client(), notificationService,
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
	appearance, appearanceErr := appearanceview.Install(engine)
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
	appearanceComponent := qml.NewQQmlComponent2(engine.QQmlEngine)
	appearanceComponent.SetParent(engine.QObject)
	appearanceURL := qt.NewQUrl3("qrc:/runix/product/AppearanceSettings.qml")
	appearanceComponent.SetData(appearanceDocument, appearanceURL)
	appearanceURL.Delete()
	if !appearanceComponent.IsReady() {
		stopNotificationUI()
		componentErr := fmt.Errorf("load appearance settings: %s", appearanceComponent.ErrorString())
		deleteEngine()
		return componentErr
	}
	engine.RootContext().SetContextProperty("runixAppearanceSettingsComponent", appearanceComponent.QObject)
	browserComponent := qml.NewQQmlComponent2(engine.QQmlEngine)
	browserComponent.SetParent(engine.QObject)
	browserURL := qt.NewQUrl3("qrc:/runix/product/BrowserSettings.qml")
	browserComponent.SetData(browserDocument, browserURL)
	browserURL.Delete()
	if !browserComponent.IsReady() {
		stopNotificationUI()
		componentErr := fmt.Errorf("load browser settings: %s", browserComponent.ErrorString())
		deleteEngine()
		return componentErr
	}
	engine.RootContext().SetContextProperty("runixBrowserSettingsComponent", browserComponent.QObject)
	calculatorComponent := qml.NewQQmlComponent2(engine.QQmlEngine)
	calculatorComponent.SetParent(engine.QObject)
	calculatorURL := qt.NewQUrl3("qrc:/runix/product/CalculatorSettings.qml")
	calculatorComponent.SetData(calculatorSettingsDocument, calculatorURL)
	calculatorURL.Delete()
	if !calculatorComponent.IsReady() {
		stopNotificationUI()
		componentErr := fmt.Errorf("load calculator settings: %s", calculatorComponent.ErrorString())
		deleteEngine()
		return componentErr
	}
	engine.RootContext().SetContextProperty("runixCalculatorSettingsComponent", calculatorComponent.QObject)
	networkComponent := qml.NewQQmlComponent2(engine.QQmlEngine)
	networkComponent.SetParent(engine.QObject)
	networkURL := qt.NewQUrl3("qrc:/runix/product/NetworkSettings.qml")
	networkComponent.SetData(networkSettingsDocument, networkURL)
	networkURL.Delete()
	if !networkComponent.IsReady() {
		stopNotificationUI()
		componentErr := fmt.Errorf("load general settings: %s", networkComponent.ErrorString())
		deleteEngine()
		return componentErr
	}
	engine.RootContext().SetContextProperty("runixNetworkSettingsComponent", networkComponent.QObject)
	formComponent := qml.NewQQmlComponent2(engine.QQmlEngine)
	formComponent.SetParent(engine.QObject)
	formURL := qt.NewQUrl3("qrc:/runix/product/ShortcutForm.qml")
	formComponent.SetData(shortcutFormDocument, formURL)
	formURL.Delete()
	if !formComponent.IsReady() {
		stopNotificationUI()
		componentErr := fmt.Errorf("load shortcut form: %s", formComponent.ErrorString())
		deleteEngine()
		return componentErr
	}
	engine.RootContext().SetContextProperty("runixShortcutFormComponent", formComponent.QObject)
	aliasComponent := qml.NewQQmlComponent2(engine.QQmlEngine)
	aliasComponent.SetParent(engine.QObject)
	aliasURL := qt.NewQUrl3("qrc:/runix/product/AliasForm.qml")
	aliasComponent.SetData(aliasFormDocument, aliasURL)
	aliasURL.Delete()
	if !aliasComponent.IsReady() {
		stopNotificationUI()
		componentErr := fmt.Errorf("load alias form: %s", aliasComponent.ErrorString())
		deleteEngine()
		return componentErr
	}
	engine.RootContext().SetContextProperty("runixAliasFormComponent", aliasComponent.QObject)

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
	shortcutProvider := shortcuts.NewProvider(shortcuts.Environment{
		DataHome: os.Getenv("XDG_DATA_HOME"), Home: os.Getenv("HOME"),
	}, desktopProvider.Browsers(), defaultBrowserID, func(id launchable.Identity) {
		if _, forgetErr := history.ForgetQueryPreferences(id); forgetErr != nil {
			fmt.Fprintf(os.Stderr, "Could not forget shortcut query preferences: %s\n", forgetErr)
		}
	})
	registry, registryErr := launchable.NewRegistry(
		desktopProvider,
		runixcommands.NewProvider(),
		shortcutProvider,
	)
	if registryErr != nil {
		cancel()
		stopNotificationUI()
		deleteEngine()
		return registryErr
	}
	defer registry.Close()
	loading := true
	state := qt.NewQAbstractListModel()
	state.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	const loadingRole = int(qt.UserRole) + 1
	state.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{
			loadingRole: []byte("loading"),
		}
	})
	state.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 {
			return qt.NewQVariant()
		}
		switch role {
		case loadingRole:
			return qt.NewQVariant8(loading)
		default:
			return qt.NewQVariant()
		}
	})

	notifyState := func() {
		parent := qt.NewQModelIndex()
		defer parent.Delete()
		index := state.Index(0, 0, parent)
		runtime.SetFinalizer(index, nil)
		defer index.Delete()
		state.DataChanged(index, index)
	}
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
	history = usage.NewSession(usage.Environment{
		StateHome: os.Getenv("XDG_STATE_HOME"), Home: os.Getenv("HOME"),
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
			notifyState()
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
	engine.RootContext().SetContextProperty("catalogState", state.QObject)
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
	iconSource := icons.New(nil, nil)
	formIcon := qt.NewQVariant14(iconSource.URL("runix-shortcut", ""))
	engine.RootContext().SetContextProperty2("shortcutFormIcon", formIcon)
	formIcon.Delete()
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
		state.Delete()
		return err
	}
	stopDesktopActions := func() {}
	stopSocket := func() {}
	stopDebug := func() {}
	stopTray := func() {}
	var lifecycle *launcher.Adapter
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		stopAppearance()
		stopScale()
		stopContentLanguage()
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
		stopNotificationUI()
		stopTray()
		stopWindowRules()
		cancel()
		if launches != nil {
			launches.stop()
		}
		if shortcutForm != nil {
			shortcutForm.stop()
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
		if calculatorUI != nil {
			calculatorUI.delete()
		}
		if networkUI != nil {
			networkUI.delete()
		}
		state.Delete()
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
	lifecycle, err = launcher.Install(engine, options.WindowControl, options.StartHidden)
	if err != nil {
		return err
	}
	confirmationUI, err = installConfirmations(app, engine, confirmationService)
	if err != nil {
		return err
	}
	historyUI, err = historyview.Install(engine, notificationService, confirmationService, displayFormat)
	if err != nil {
		return err
	}
	calculatorUI = installCalculatorView(engine, calculatorRuntime, currencyService, notificationService, displayFormat)
	networkUI = installNetworkSettings(engine, networkManager, notificationService)
	launches = installLaunch(engine, results, lifecycle, registry, notificationService)
	favorites = installFavorites(engine, history, results, registry.Catalog)
	aliases = installAliases(engine, history, results, registry.Catalog, iconSource)
	rankingReset = installRankingReset(
		engine, history, results, registry.Catalog, notificationService, confirmationService,
	)
	hiddenShortcutStartup := options.StartHidden && options.InitialOperation == ""
	shortcutSetup = installShortcuts(ctx, app, engine, hiddenShortcutStartup, func(serial uint32) {
		if stopped {
			return
		}
		if toggleErr := lifecycle.Enqueue("toggle"); toggleErr != nil {
			notificationService.Create(notifications.Message{
				Source: "shortcut", Group: "toggle", Severity: notifications.Error,
				Title: "Could not toggle runix", SessionDetails: toggleErr.Error(),
			})
			return
		}
		shortcutSetup.activate(serial)
	}, notificationService, confirmationService)
	browserPreferences = installBrowserSettings(engine, desktopProvider.Browsers(), notificationService)
	calculatorUI.help = &calculatorHelp{
		browsers: desktopProvider.Browsers(), preference: browserPreferences.preference, publisher: notificationService,
	}
	shortcutForm = installShortcutForm(engine, shortcutProvider, desktopProvider.Browsers(),
		defaultBrowserID, func() bool { return browserPreferences.preference != nil },
		notificationService, confirmationService)
	shortcutForm.confirmationChanged = confirmationUI.refresh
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
	debugCleanup, err := installDebug(engine, root, options.DebugOptions,
		confirmationService, notificationService, &searchInput)
	if err != nil {
		return err
	}
	stopDebug = debugCleanup
	launches.controller.SetNavigationHandler(func(destination string) bool {
		navigation := ""
		switch destination {
		case "settings":
			navigation = "openSettingsFromCommand()"
		case "create-shortcut":
			navigation = "openShortcutFormFromCommand()"
		case "notifications-history":
			navigation = "openNotificationsHistoryFromCommand()"
		default:
			return false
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
		return value.ToBool()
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
	stopTray = tray.InstallProduct(lifecycle.Request)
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
			loading = current.Loading()
			launches.controller.SetCatalog(current)
			browserPreferences.refresh()
			captureSearch()
			if aliases != nil {
				aliases.catalogChanged()
			}
			if catalogChanged {
				results.RefreshCatalog(iconsChanged)
			} else if iconsChanged {
				results.RefreshIcons()
			}
			parent := qt.NewQModelIndex()
			defer parent.Delete()
			index := state.Index(0, 0, parent)
			runtime.SetFinalizer(index, nil)
			defer index.Delete()
			state.DataChanged(index, index)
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
