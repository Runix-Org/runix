// Package qmlbridge owns the laboratory GUI and its bounded Qt adapters.
package qmlbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"

	"runix/internal/activation"
	"runix/internal/appearance"
	"runix/internal/choices"
	"runix/internal/commands"
	"runix/internal/datadb"
	"runix/internal/search"
	"runix/internal/table"
	"runix/internal/theme"
	"runix/internal/translation"
	"runix/internal/translationlanguage"
	"runix/internal/ui/appearanceview"
	"runix/internal/ui/choiceview"
	"runix/internal/ui/detailview"
	"runix/internal/ui/formview"
	"runix/internal/ui/icons"
	"runix/internal/ui/launcher"
	"runix/internal/ui/orderedlanguageview"
	"runix/internal/ui/searchview"
	"runix/internal/ui/semanticdebug"
	"runix/internal/ui/shared"
	"runix/internal/ui/tableview"
	"runix/internal/ui/tray"
	"runix/internal/ui/windowpolicy"
	"runix/internal/uidebug"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
)

// Options selects explicit laboratory integrations.
type Options struct {
	HyprlandWindow   bool
	DebugSocket      string
	ActivationSocket string
	StartHidden      bool
	Activate         func(string)
	TableRecords     []table.Record
	IconThemePaths   []string
	IconThemes       []string
	DetailContent    func(string) (string, string)
	DetailLink       func(string)
	ControlsGallery  []byte
	DetailSpecimen   []byte
}

// Run owns the GUI thread until explicit quit. Call once from main.
// Search must honor cancellation and must not access Qt.
// The embedded document owns the visual tree.
// Hyprland sizing is opt-in and targets only this process's window.
func Run(
	args []string, document []byte, find search.Find,
	options Options,
) error {
	if options.StartHidden && options.ActivationSocket == "" {
		return fmt.Errorf("start-hidden requires an activation socket")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	app := qt.NewQApplication(args)
	defer app.Delete()
	qt.QGuiApplication_SetQuitOnLastWindowClosed(false)
	qt.QCoreApplication_SetApplicationName("runix-ui-lab")
	qt.QGuiApplication_SetDesktopFileName("runix-ui-lab")

	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return fmt.Errorf("read laboratory home directory: %w", homeErr)
	}
	engine := qml.NewQQmlApplicationEngine()
	appearanceEnv := appearance.Environment{
		DataHome:  os.Getenv("XDG_DATA_HOME"),
		StateHome: os.Getenv("XDG_STATE_HOME"), Home: home,
	}
	data, dataErr := datadb.Open(context.Background(), datadb.Environment{
		DataHome: appearanceEnv.DataHome, Home: appearanceEnv.Home,
	})
	if dataErr != nil {
		engine.Delete()
		return dataErr
	}
	defer func() { _ = data.Close(context.Background()) }()
	catalog, catalogErr := theme.Bundled()
	if catalogErr != nil {
		engine.Delete()
		return catalogErr
	}
	appearance, appearanceErr := appearanceview.Install(engine, appearanceEnv, catalog, data)
	if appearanceErr != nil {
		engine.Delete()
		return appearanceErr
	}
	defer appearance.Delete()
	if controlsErr := shared.Install(engine); controlsErr != nil {
		engine.Delete()
		return controlsErr
	}
	source := icons.New(options.IconThemePaths, options.IconThemes)
	var activate func(searchview.Activation)
	if options.Activate != nil {
		activate = func(captured searchview.Activation) { options.Activate(captured.Record.ID) }
	}
	results, err := searchview.Install(engine, find, activate, source)
	if err != nil {
		engine.Delete()
		return err
	}
	defer results.Delete()
	stopDebug := func() {}
	var grid *tableview.Adapter
	var form *formview.Adapter
	var choiceAdapters []*choiceview.Adapter
	var orderedLanguages *orderedlanguageview.Adapter
	var labConfirmation *labConfirmationAdapter
	var detail *detailview.Adapter
	defer func() {
		appearance.Stop()
		stopDebug()
		if labConfirmation != nil {
			labConfirmation.Stop()
		}
		results.Stop()
		if grid != nil {
			grid.Stop()
		}
		if form != nil {
			form.Stop()
		}
		if detail != nil {
			detail.Stop()
		}
		for _, adapter := range choiceAdapters {
			adapter.Stop()
		}
		if orderedLanguages != nil {
			orderedLanguages.Stop()
		}
		qt.QCoreApplication_SendPostedEvents2(nil, int(qt.QEvent__MetaCall))
		if labConfirmation != nil {
			labConfirmation.Delete()
		}
		engine.Delete() // QML objects die before the context model.
		if grid != nil {
			grid.Delete()
		}
		if form != nil {
			form.Delete()
		}
		if detail != nil {
			detail.Delete()
		}
		for _, adapter := range choiceAdapters {
			adapter.Delete()
		}
		if orderedLanguages != nil {
			orderedLanguages.Delete()
		}
	}()
	labConfirmation, err = installLabConfirmation(app, engine)
	if err != nil {
		return err
	}
	grid, err = tableview.Install(engine, options.TableRecords, options.Activate)
	if err != nil {
		return err
	}
	form, err = formview.Install(engine)
	if err != nil {
		return err
	}
	detail, err = detailview.Install(engine, options.DetailContent, options.DetailLink)
	if err != nil {
		return err
	}
	if len(options.ControlsGallery) > 0 {
		orderedLanguages, err = orderedlanguageview.Install(engine, "galleryPreferredLanguageOps")
		if err != nil {
			return err
		}
		languageCatalog := translationlanguage.Catalog()
		languageRows := make([]struct {
			ID         string   `json:"id"`
			Name       string   `json:"name"`
			NativeName string   `json:"nativeName"`
			Aliases    []string `json:"aliases"`
		}, len(languageCatalog))
		for index, language := range languageCatalog {
			languageRows[index] = struct {
				ID         string   `json:"id"`
				Name       string   `json:"name"`
				NativeName string   `json:"nativeName"`
				Aliases    []string `json:"aliases"`
			}{language.ID, language.Name, language.NativeName, language.Aliases}
		}
		languageJSON, marshalErr := json.Marshal(languageRows)
		if marshalErr != nil {
			return fmt.Errorf("encode laboratory language catalog: %w", marshalErr)
		}
		languageValue := qt.NewQVariant14(string(languageJSON))
		runtime.SetFinalizer(languageValue, nil)
		engine.RootContext().SetContextProperty2("galleryLanguages", languageValue)
		languageValue.Delete()
		languageItems := make([]choices.Item, 0, len(languageCatalog))
		for _, language := range languageCatalog {
			languageItems = append(languageItems, choices.Item{
				ID: language.ID, Name: language.Name, Code: language.ID,
				Terms: append([]string{language.NativeName}, language.Aliases...), Available: true,
			})
		}
		languageView, choiceErr := choiceview.Install(engine, "galleryLanguageChoices", languageItems, nil)
		if choiceErr != nil {
			return choiceErr
		}
		choiceAdapters = append(choiceAdapters, languageView)
		providerCatalog := translation.Providers()
		// Admission metadata is local; gallery construction never starts a translation service.
		providerView, choiceErr := choiceview.Install(
			engine, "galleryProviderChoices", translation.ProviderChoices(providerCatalog), nil,
		)
		if choiceErr != nil {
			return choiceErr
		}
		choiceAdapters = append(choiceAdapters, providerView)
		sourceView, choiceErr := choiceview.Install(
			engine, "gallerySourceChoices", translation.LanguageChoices(providerCatalog[0], true, "ru"), nil,
		)
		if choiceErr != nil {
			return choiceErr
		}
		choiceAdapters = append(choiceAdapters, sourceView)
		targetView, choiceErr := choiceview.Install(
			engine, "galleryTargetChoices", translation.LanguageChoices(providerCatalog[0], false, "en"), nil,
		)
		if choiceErr != nil {
			return choiceErr
		}
		choiceAdapters = append(choiceAdapters, targetView)
		longItems := make([]choices.Item, 240)
		for index := range longItems {
			longItems[index] = choices.Item{
				ID: fmt.Sprintf("lab-code-%02d", index), Name: fmt.Sprintf("Laboratory language entry %02d", index),
				Code: fmt.Sprintf("x-laboratory-long-code-%02d", index), Group: "Laboratory fixture",
				Available: index%5 != 0,
			}
			if !longItems[index].Available {
				longItems[index].Reason = "Laboratory-only disabled example. This explanation is intentionally long " +
					"to test wrapping and readable row geometry."
			}
		}
		longView, choiceErr := choiceview.Install(engine, "galleryLongChoices", longItems, nil)
		if choiceErr != nil {
			return choiceErr
		}
		choiceAdapters = append(choiceAdapters, longView)
	}
	if policyErr := windowpolicy.Install(engine); policyErr != nil {
		return policyErr
	}
	stopWindow, err := windowpolicy.InstallHyprland(engine, options.HyprlandWindow)
	if err != nil {
		return err
	}
	defer stopWindow()
	lifecycle, err := launcher.Install(engine, options.HyprlandWindow, options.StartHidden)
	if err != nil {
		return err
	}
	stopActivationSocket := func() {}
	stopActivation := func() {
		stopActivationSocket()
		lifecycle.Stop()
	}
	defer stopActivation()
	var debug *semanticdebug.Adapter
	if options.DebugSocket != "" {
		debug, err = semanticdebug.Install(engine)
		if err != nil {
			return err
		}
		stopDebug = debug.Stop
	}
	if len(options.ControlsGallery) > 0 {
		gallery := qml.NewQQmlComponent2(engine.QQmlEngine)
		gallery.SetParent(engine.QObject)
		galleryURL := qt.NewQUrl3("qrc:/runix/ui-lab/ControlsGallery.qml")
		gallery.SetData(options.ControlsGallery, galleryURL)
		galleryURL.Delete()
		if !gallery.IsReady() {
			return fmt.Errorf("load controls gallery: %s", gallery.ErrorString())
		}
		engine.RootContext().SetContextProperty("controlsGalleryComponent", gallery.QObject)
	}
	if len(options.DetailSpecimen) > 0 {
		component := qml.NewQQmlComponent2(engine.QQmlEngine)
		component.SetParent(engine.QObject)
		componentURL := qt.NewQUrl3("qrc:/runix/ui-lab/DetailSpecimen.qml")
		component.SetData(options.DetailSpecimen, componentURL)
		componentURL.Delete()
		if !component.IsReady() {
			return fmt.Errorf("load detail specimen: %s", component.ErrorString())
		}
		engine.RootContext().SetContextProperty("detailSpecimenComponent", component.QObject)
	}
	url := qt.NewQUrl3("qrc:/runix/ui-lab/Main.qml")
	defer url.Delete()
	engine.LoadData2(document, url)
	if len(engine.RootObjects()) == 0 {
		return fmt.Errorf("load UI laboratory QML: no root object; see Qt errors above")
	}
	if options.ActivationSocket != "" {
		stopSocket, listenErr := activation.Listen(options.ActivationSocket, func(
			requestContext context.Context, request commands.Request,
		) (func(), error) {
			if err := requestContext.Err(); err != nil {
				return nil, err
			}
			operation, resolveErr := commands.Resolve(request)
			if resolveErr != nil {
				return nil, resolveErr
			}
			return lifecycle.EnqueueAfterReply(operation)
		})
		if listenErr != nil {
			return listenErr
		}
		stopActivationSocket = stopSocket
	}
	if debug != nil {
		stopSocket, listenErr := uidebug.Listen(options.DebugSocket, debug.Handle)
		if listenErr != nil {
			return listenErr
		}
		stopDebug = func() {
			debug.Stop()
			stopSocket()
		}
	}
	stopTray := tray.Install(lifecycle.Request)
	defer stopTray()
	app.OnAboutToQuit(func() {
		appearance.Stop()
		results.Stop()
		grid.Stop()
		form.Stop()
		detail.Stop()
		if debug != nil {
			debug.Stop()
		}
		stopActivation()
		stopDebug()
		stopWindow()
		stopTray()
		labConfirmation.Stop()
		if orderedLanguages != nil {
			orderedLanguages.Stop()
		}
		qt.QCoreApplication_SendPostedEvents2(nil, int(qt.QEvent__MetaCall))
	})
	fmt.Printf("UI backend: %s\n", qt.QGuiApplication_PlatformName())
	if code := qt.QApplication_Exec(); code != 0 {
		return fmt.Errorf("UI event loop exited with code %d", code)
	}
	return nil
}
