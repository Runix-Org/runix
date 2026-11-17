package product

import (
	"fmt"
	"sort"
	"time"

	"github.com/mappu/miqt/qt6/mainthread"
	"runix/internal/calculator"
	"runix/internal/notifications"
)

type calculatorSettingsSnapshot struct {
	Revision    uint64                      `json:"revision"`
	Busy        bool                        `json:"busy"`
	Probing     bool                        `json:"probing"`
	Saving      bool                        `json:"saving"`
	Available   bool                        `json:"available"`
	PolicyReady bool                        `json:"policy_ready"`
	Status      string                      `json:"status"`
	Guidance    string                      `json:"guidance"`
	Path        string                      `json:"path"`
	Version     string                      `json:"version"`
	Interval    calculator.CurrencyInterval `json:"interval"`
	RefreshBusy bool                        `json:"refresh_busy"`
	Error       string                      `json:"error"`
	Sources     []calculatorSettingsSource  `json:"sources"`
}

type calculatorSettingsSource struct {
	Index     int    `json:"index"`
	Label     string `json:"label"`
	Quote     string `json:"quote"`
	Checked   string `json:"checked"`
	Available string `json:"available"`
	Error     string `json:"error"`
	Pending   bool   `json:"pending"`
}

func (v *calculatorView) settingsPublish() {
	s := &v.value.Settings
	s.Revision++
	s.Error = v.settingsFailure
	s.Available = v.value.Availability.Status == calculator.Available
	s.PolicyReady = v.currency != nil
	if !s.PolicyReady {
		s.Error = "Currency settings are not available. Check access to your configuration directory."
	}
	s.Status, s.Guidance = calculator.DescribeAvailability(v.value.Availability)
	s.Path = v.value.Availability.Path
	s.Version = "Runtime version: unknown."
	if version := v.value.Availability.BuildVersion; version != "" {
		s.Version += " Bridge built with libqalculate headers " + version + "."
	}
	if v.currency != nil {
		state := v.currency.State()
		s.Interval = state.Interval
		s.RefreshBusy = state.Pending || v.refreshDone != nil
		v.value.RefreshBusy = s.RefreshBusy
		if s.Error == "" {
			s.Error = state.LastError
		}
		s.Sources = nil
		freshness := state.Sources
		if len(v.rateSources) > 0 {
			freshness = v.currency.StateForSources(v.rateSources)
		}
		sort.Slice(freshness, func(i, j int) bool { return freshness[i].Index < freshness[j].Index })
		for _, source := range freshness {
			label := currencySourceLabel(source.Index)
			s.Sources = append(s.Sources, calculatorSettingsSource{
				Index: source.Index, Label: label, Quote: calculatorDate(source.QuoteTime),
				Checked: calculatorDate(source.CheckedAt), Available: calculatorDate(source.AvailableAt),
				Error: source.Error, Pending: source.Pending,
			})
		}
	}
	v.publish()
}

func calculatorDate(value time.Time) string {
	if value.IsZero() {
		return "unknown"
	}
	return value.UTC().Format("2006-01-02 15:04 UTC")
}

func (v *calculatorView) settingsCommand(c calculatorCommand) bool {
	if c.Action == "settings-active" {
		v.settingsActive = c.Active
		if c.Active && !v.value.Settings.Busy && !v.value.Settings.RefreshBusy {
			v.probe(false)
		}
		return true
	}
	if !v.settingsActive || c.SettingsRevision != v.value.Settings.Revision || v.value.Settings.Busy {
		return false
	}
	switch c.Action {
	case "probe":
		if v.value.Settings.RefreshBusy {
			return false
		}
		v.probe(true)
	case "interval":
		if v.currency == nil {
			return false
		}
		v.value.Settings.Busy, v.value.Settings.Saving, v.settingsFailure = true, true, ""
		v.settingsPublish()
		v.settingsWorker.Add(1)
		go func() {
			defer v.settingsWorker.Done()
			err := v.currency.SetInterval(c.Interval)
			mainthread.Start(func() {
				if v.stopped {
					return
				}
				v.value.Settings.Busy, v.value.Settings.Saving = false, false
				if err != nil {
					v.settingsError("Could not save currency update settings", err)
				}
				v.settingsPublish()
			})
		}()
	case "settings-refresh-rates":
		if v.currency == nil || !v.value.Settings.Available || v.value.Settings.RefreshBusy {
			return false
		}
		v.settingsFailure = ""
		v.refresh()
	default:
		return false
	}
	return true
}

func (v *calculatorView) settingsError(summary string, err error) {
	v.settingsFailure = err.Error()
	if v.publisher != nil {
		v.publisher.Publish(notifications.Message{
			Severity: notifications.Error, Summary: summary, Details: err.Error(), Key: "calculator:settings",
		})
	}
}

func (v *calculatorView) probe(reportFailure bool) {
	v.value.Settings.Busy, v.value.Settings.Probing, v.settingsFailure = true, true, ""
	v.settingsPublish()
	v.settingsWorker.Add(1)
	go func() {
		defer v.settingsWorker.Done()
		availability := v.runtime.Probe()
		var sources []calculator.CurrencySource
		if availability.Status == calculator.Available {
			if rates, err := v.runtime.CurrencySources(); err == nil {
				for _, rate := range rates {
					sources = append(sources, calculator.CurrencySource{Index: rate.Index, Timestamp: rate.Timestamp})
				}
			}
		}
		mainthread.Start(func() {
			if v.stopped {
				return
			}
			v.value.Availability = availability
			v.rateSources = sources
			v.value.Settings.Busy, v.value.Settings.Probing = false, false
			if availability.Status != calculator.Available && reportFailure && v.publisher != nil {
				v.publisher.Publish(notifications.Message{
					Severity: notifications.Error, Summary: "Calculator is not available",
					Details: availability.Detail, Key: "calculator:settings",
				})
			} else if availability.Status == calculator.Available {
				v.controller.Refresh()
			}
			v.settingsPublish()
		})
	}()
}

func (v *calculatorView) currencyChanged() {
	if v.stopped {
		return
	}
	state := v.currency.State()
	v.value.RefreshBusy = state.Pending || v.refreshDone != nil
	if state.LastError != "" && state.LastError != v.lastCurrencyError && v.publisher != nil {
		v.publisher.Publish(notifications.Message{
			Severity: notifications.Error, Summary: "Could not update all exchange rates",
			Details: state.LastError, Key: "calculator:rates",
		})
	}
	v.lastCurrencyError = state.LastError
	v.settingsPublish()
}

func currencySourceLabel(index int) string {
	switch index {
	case 1:
		return "ECB"
	case 2:
		return "Coinbase BTC"
	case 3:
		return "Supplementary rates"
	case 4:
		return "BYN rates"
	default:
		return fmt.Sprintf("Source %d", index)
	}
}
