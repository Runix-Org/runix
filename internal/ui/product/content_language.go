package product

import (
	"fmt"

	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/contentlanguage"
	"runix/internal/notifications"
)

func installContentLanguage(engine *qml.QQmlApplicationEngine, policy *contentlanguage.Controller,
	restart func() error, publisher notifications.Publisher,
) func() {
	return installRestartableChoice(engine, restartableChoice{
		contextName: "contentLanguageState",
		choices:     contentlanguage.Choices(),
		snapshot: func(pending bool, operationError string) any {
			return struct {
				contentlanguage.Snapshot
				Pending        bool   `json:"pending"`
				OperationError string `json:"operation_error"`
			}{policy.Snapshot(), pending, operationError}
		},
		validate: contentlanguage.Validate,
		unchanged: func(code string) bool {
			state := policy.Snapshot()
			return !state.Invalid && code == state.Committed
		},
		save:               policy.Save,
		restartRequired:    func() bool { return policy.Snapshot().RestartRequired },
		restartRequiredErr: fmt.Errorf("content language restart is not required"),
		restart:            restart,
		report: func(err error) {
			publisher.Create(notifications.Message{
				Source: "content-language", Group: "settings", Severity: notifications.Warning,
				Title: "Could not change content language", SessionDetails: err.Error(),
			})
		},
	})
}
