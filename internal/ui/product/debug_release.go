//go:build !devtools

package product

import (
	"sync/atomic"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/confirmation"
	"runix/internal/notifications"
)

// DebugOptions is empty in builds without development tools.
type DebugOptions struct{}

func installDebug(_ *qml.QQmlApplicationEngine, _ *qt.QObject, _ DebugOptions,
	_ *confirmation.Service, _ *notifications.Service, _ *atomic.Pointer[catalogSearch],
) (func(), error) {
	return func() {}, nil
}
