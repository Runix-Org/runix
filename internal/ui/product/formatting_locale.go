package product

import (
	"fmt"
	"time"

	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
	"runix/internal/ui/localeformat"
)

type formattingLocalePreview struct {
	Date     string `json:"date"`
	DateTime string `json:"date_time"`
	Number   string `json:"number"`
	Percent  string `json:"percent"`
}

func installFormattingLocale(engine *qml.QQmlApplicationEngine, policy *formattinglocale.Controller,
	catalog *formattinglocale.Catalog, restart func() error, publisher notifications.Publisher,
) func() {
	return installRestartableChoice(engine, restartableChoice{
		contextName: "formattingLocaleState",
		choices:     catalog.Choices(),
		snapshot: func(pending bool, operationError string) any {
			state := policy.Snapshot()
			running := localeformat.New(policy.Effective())
			sampleDate := time.Date(2026, time.July, 9, 17, 8, 6, 0, time.FixedZone("sample", 5*3600+30*60))
			runningPreview := makeFormattingLocalePreview(running, sampleDate)
			running.Close()
			selectedPreview := runningPreview
			if state.Committed != state.Effective {
				committedPolicy, _ := policy.Preview(state.Committed)
				selected := localeformat.New(committedPolicy)
				selectedPreview = makeFormattingLocalePreview(selected, sampleDate)
				selected.Close()
			}
			return struct {
				formattinglocale.Snapshot
				Pending        bool                    `json:"pending"`
				OperationError string                  `json:"operation_error"`
				Preview        formattingLocalePreview `json:"preview"`
				RunningPreview formattingLocalePreview `json:"running_preview"`
			}{state, pending, operationError, selectedPreview, runningPreview}
		},
		validate: catalog.Validate,
		unchanged: func(code string) bool {
			state := policy.Snapshot()
			return !state.Invalid && code == state.Committed
		},
		save:               policy.Save,
		restartRequired:    func() bool { return policy.Snapshot().RestartRequired },
		restartRequiredErr: fmt.Errorf("formatting locale restart is not required"),
		restart:            restart,
		report: func(err error) {
			publisher.Create(notifications.Message{
				Source: "formatting-locale", Group: "settings", Severity: notifications.Warning,
				Title: "Could not change formatting locale", SessionDetails: err.Error(),
			})
		},
	})
}

func makeFormattingLocalePreview(formatter *localeformat.Formatter, sampleDate time.Time) formattingLocalePreview {
	return formattingLocalePreview{
		Date: formatter.Date(sampleDate), DateTime: formatter.DateTime(sampleDate, true),
		Number: formatter.Number(12345.678, 2), Percent: formatter.Percent(.256, 1),
	}
}
