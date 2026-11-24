package product

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/calculator"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
)

type calculatorCommand struct {
	Action           string                      `json:"action"`
	Text             string                      `json:"text"`
	Active           bool                        `json:"active"`
	InputRevision    uint64                      `json:"input_revision"`
	ResultRevision   uint64                      `json:"result_revision"`
	SettingsRevision uint64                      `json:"settings_revision"`
	Interval         calculator.CurrencyInterval `json:"interval"`
}

type calculatorSnapshot struct {
	InputRevision       uint64                     `json:"input_revision"`
	ResultRevision      uint64                     `json:"result_revision"`
	Status              calculator.QueryStatus     `json:"status"`
	Visible             bool                       `json:"visible"`
	Copyable            bool                       `json:"copyable"`
	Expression          string                     `json:"expression"`
	Answer              string                     `json:"answer"`
	Approximate         bool                       `json:"approximate"`
	Currency            bool                       `json:"currency"`
	Warning             string                     `json:"warning"`
	InitialSelection    bool                       `json:"initial_selection"`
	Availability        calculator.Availability    `json:"availability"`
	ReplacementRevision uint64                     `json:"replacement_revision"`
	ReplacementText     string                     `json:"replacement_text"`
	RefreshBusy         bool                       `json:"refresh_busy"`
	Settings            calculatorSettingsSnapshot `json:"settings"`
}

// calculatorView owns GUI adaptation only; calculation and rate policy stay in calculator.
type calculatorView struct {
	model           *qt.QAbstractListModel
	runtime         *calculator.Runtime
	format          formattinglocale.Formatter
	currency        *calculator.CurrencyService
	publisher       notifications.Publisher
	controller      *calculator.Controller
	value           calculatorSnapshot
	encoded         string
	active          bool
	stopped         bool
	refreshCancel   context.CancelFunc
	refreshDone     chan struct{}
	settingsActive  bool
	settingsWorker  sync.WaitGroup
	rateSources     []calculator.CurrencySource
	help            *calculatorHelp
	settingsFailure string
}

const (
	calculatorSnapshotRole = int(qt.UserRole) + 1 + iota
	calculatorCommandRole
)

func installCalculatorView(
	engine *qml.QQmlApplicationEngine, native *calculator.Runtime,
	currency *calculator.CurrencyService, publisher notifications.Publisher,
	format formattinglocale.Formatter,
) *calculatorView {
	v := &calculatorView{
		model: qt.NewQAbstractListModel(), runtime: native, currency: currency, publisher: publisher,
		format: format,
	}
	v.value.Availability.Status = calculator.NotLoaded
	v.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent.IsValid() {
			return 0
		}
		return 1
	})
	v.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{calculatorSnapshotRole: []byte("snapshot"), calculatorCommandRole: []byte("command")}
	})
	v.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() || index.Row() != 0 || role != calculatorSnapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(v.encoded)
	})
	v.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	v.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if v.stopped || !index.IsValid() || index.Row() != 0 || role != calculatorCommandRole {
			return false
		}
		var command calculatorCommand
		return json.Unmarshal([]byte(value.ToString()), &command) == nil && v.command(command)
	})
	evaluate := func(ctx context.Context, input string) calculator.QueryResult {
		availability := native.State()
		if availability.Status != calculator.NotLoaded && availability.Status != calculator.Available {
			return calculator.QueryResult{
				Result: calculator.Result{Input: input, Outcome: calculator.Unavailable},
				Reason: calculator.IntentReason(calculator.Unavailable),
			}
		}
		return native.EvaluateQuery(ctx, input)
	}
	v.controller = calculator.NewController(evaluate, mainthread.Start, v.apply)
	v.controller.SetActive(false)
	engine.RootContext().SetContextProperty("calculatorState", v.model.QObject)
	v.settingsPublish()
	return v
}

func (v *calculatorView) command(c calculatorCommand) bool {
	if v.stopped {
		return false
	}
	switch c.Action {
	case "settings-active", "probe", "interval", "settings-refresh-rates":
		return v.settingsCommand(c)
	case "query":
		v.controller.Submit(c.InputRevision, c.Text)
	case "active":
		v.active = c.Active
		v.controller.SetActive(c.Active)
	case "selection-moved":
		v.controller.SelectionMoved(c.InputRevision)
	case "copy", "copy-expression", "put-answer":
		return v.act(c)
	case "help":
		return v.active && v.value.Visible && v.help != nil && v.help.open()
	case "refresh-rates":
		state := v.controller.State()
		if !v.active || v.currency == nil || v.value.RefreshBusy ||
			state.InputRevision != c.InputRevision || state.CalculationRevision != c.ResultRevision ||
			(!state.Syntax.Currency && !state.CurrencyUsed) ||
			(state.Status != calculator.QueryReady && state.Reason != calculator.IntentCurrencyAbsent) {
			return false
		}
		v.refresh()
	default:
		return false
	}
	return true
}

func (v *calculatorView) apply(s calculator.Snapshot) {
	if v.stopped {
		return
	}
	v.value.InputRevision = s.InputRevision
	v.value.ResultRevision = s.CalculationRevision
	v.value.Status = s.Status
	v.value.Visible = s.Status == calculator.QueryReady || s.Reason == calculator.IntentCurrencyAbsent
	v.value.Copyable = s.Status == calculator.QueryReady
	v.value.Expression = s.Input
	v.value.Answer = s.CopyAnswer
	v.value.Approximate = s.Approximate
	v.value.Currency = s.Syntax.Currency || s.CurrencyUsed
	v.value.InitialSelection = s.InitialSelection
	if s.Status == calculator.QueryReady || s.Status == calculator.QueryHidden || v.value.Availability.Status == "" {
		v.value.Availability = v.runtime.State()
	}
	v.value.Warning = ""
	if s.Reason == calculator.IntentCurrencyAbsent {
		v.value.Answer = "Exchange rates are unavailable. Update exchange rates to try again."
	} else if s.CurrencyUsed && v.currency != nil {
		v.value.Warning = currencyWarning(v.currency.StateForSources(s.CurrencySources), v.format)
	}
	v.settingsPublish()
}

func currencyWarning(sources []calculator.CurrencyFreshness, format formattinglocale.Formatter) string {
	var lines []string
	for _, source := range sources {
		if !source.Stale {
			continue
		}
		date := func(value time.Time) string {
			if value.IsZero() {
				return "unknown"
			}
			return format.Date(value.UTC())
		}
		lines = append(lines, fmt.Sprintf("Rates may be old. Quote date: %s. Last checked: %s. Available data: %s.",
			date(source.QuoteTime), date(source.CheckedAt), date(source.AvailableAt)))
	}
	return strings.Join(lines, "\n")
}

func (v *calculatorView) publish() {
	data, _ := json.Marshal(v.value)
	v.encoded = string(data)
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	index := v.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	v.model.DataChanged(index, index)
}

func validCalculatorTarget(s calculator.Snapshot, c calculatorCommand, active bool) bool {
	return active && s.Status == calculator.QueryReady &&
		s.InputRevision == c.InputRevision && s.CalculationRevision == c.ResultRevision
}

func (v *calculatorView) act(c calculatorCommand) bool {
	s := v.controller.State()
	if v.stopped || !validCalculatorTarget(s, c, v.active) {
		return false
	}
	switch c.Action {
	case "copy", "copy-expression":
		text := s.CopyAnswer
		if c.Action == "copy-expression" {
			text = s.Input + " = " + text
		}
		qt.QGuiApplication_Clipboard().SetText(text)
		if v.publisher != nil {
			v.publisher.Create(notifications.Message{
				Source: "calculator", Group: "copy", Severity: notifications.Success,
				Title: "Copied calculator result", Persistence: notifications.Ephemeral,
			})
		}
	case "put-answer":
		v.value.ReplacementRevision++
		v.value.ReplacementText = s.CopyAnswer
		v.publish()
	default:
		return false
	}
	return true
}

func (v *calculatorView) currencyCommitted(revision uint64) {
	if !v.stopped {
		v.controller.RefreshCurrency(revision)
	}
}

func (v *calculatorView) refresh() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	v.refreshCancel, v.refreshDone = cancel, done
	v.value.RefreshBusy = true
	v.settingsPublish()
	go func() {
		defer close(done)
		_ = v.currency.Refresh(ctx)
		mainthread.Start(func() {
			if v.stopped {
				return
			}
			cancel()
			v.refreshCancel, v.refreshDone = nil, nil
			v.value.RefreshBusy = false
			v.currencyChanged()
			v.apply(v.controller.State())
		})
	}()
}

func (v *calculatorView) stop() {
	if v.stopped {
		return
	}
	v.stopped = true
	if v.help != nil {
		v.help.stop()
	}
	if v.refreshCancel != nil {
		v.refreshCancel()
		<-v.refreshDone
	}
	v.settingsWorker.Wait()
	v.controller.Close()
}

func (v *calculatorView) delete() {
	v.stop()
	v.model.Delete()
}
