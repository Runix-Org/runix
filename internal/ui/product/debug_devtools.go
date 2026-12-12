//go:build devtools

package product

import (
	_ "embed"
	"fmt"
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
	"runix/internal/notifications"
	"runix/internal/ui/qmlasset"
	"runix/internal/ui/semanticdebug"
	"runix/internal/uidebug"
)

//go:embed Debug.qml.gz
var debugDocumentGzip string

var debugDocument = qmlasset.MustDecode("Debug.qml", debugDocumentGzip)

// DebugOptions enables explicitly requested development instrumentation.
type DebugOptions struct {
	DebugSocket string
}

func installDebug(engine *qml.QQmlApplicationEngine, root *qt.QObject, options DebugOptions,
	confirmations *confirmation.Service, publisher *notifications.Service, source *atomic.Pointer[catalogSearch],
) (func(), error) {
	if options.DebugSocket == "" {
		return func() {}, nil
	}
	adapter, err := semanticdebug.Install(engine)
	if err != nil {
		return nil, err
	}
	stopFixtures := installConfirmationFixtures(engine, confirmations, publisher)
	engine.RootContext().SetContextProperty("productDebugWindow", root)
	component := qml.NewQQmlComponent2(engine.QQmlEngine)
	defer component.Delete()
	url := qt.NewQUrl3("qrc:/runix/product/Debug.qml")
	defer url.Delete()
	component.SetData(debugDocument, url)
	if !component.IsReady() {
		stopFixtures()
		adapter.Stop()
		return nil, fmt.Errorf("load product debug controls: %s", component.ErrorString())
	}
	object := component.Create(engine.RootContext())
	if object == nil {
		stopFixtures()
		adapter.Stop()
		return nil, fmt.Errorf("create product debug controls: see Qt errors above")
	}
	object.SetParent(engine.RootContext().QObject)
	stopSocket, err := uidebug.Listen(options.DebugSocket, searchDiagnosticHandler(source, adapter.Handle))
	if err != nil {
		stopFixtures()
		adapter.Stop()
		return nil, err
	}
	return func() {
		stopFixtures()
		adapter.Stop()
		stopSocket()
	}, nil
}
