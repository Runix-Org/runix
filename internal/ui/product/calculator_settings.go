package product

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mappu/miqt/qt6/mainthread"
	"runix/internal/calculator"
	"runix/internal/notifications"
)

type calculatorSettingsSnapshot struct {
	Revision       uint64                      `json:"revision"`
	Busy           bool                        `json:"busy"`
	Probing        bool                        `json:"probing"`
	Saving         bool                        `json:"saving"`
	Available      bool                        `json:"available"`
	PolicyReady    bool                        `json:"policy_ready"`
	Status         string                      `json:"status"`
	Guidance       string                      `json:"guidance"`
	RatesStatus    string                      `json:"rates_status"`
	EngineGuidance string                      `json:"engine_guidance"`
	Diagnostics    string                      `json:"diagnostics"`
	Path           string                      `json:"path"`
	Version        string                      `json:"version"`
	Interval       calculator.CurrencyInterval `json:"interval"`
	RefreshBusy    bool                        `json:"refresh_busy"`
	Error          string                      `json:"error"`
	Sources        []calculatorSettingsSource  `json:"sources"`
}

type calculatorSettingsSource struct {
	Index     int    `json:"index"`
	Label     string `json:"label"`
	Quote     string `json:"quote"`
	Checked   string `json:"checked"`
	Available string `json:"available"`
	Error     string `json:"error"`
	Pending   bool   `json:"pending"`
	Status    string `json:"status"`
	Attempted string `json:"attempted"`
}

func (v *calculatorView) settingsPublish() {
	s := &v.value.Settings
	s.Revision++
	s.Error = ""
	if v.settingsFailure != "" {
		s.Error = "Could not save currency update settings. Try again."
	}
	s.Available = v.value.Availability.Status == calculator.Available
	s.PolicyReady = v.currency != nil
	if !s.PolicyReady {
		s.Error = "Currency settings are not available. Check access to your configuration directory."
	}
	s.Status, s.Guidance = calculator.DescribeAvailability(v.value.Availability)
	s.EngineGuidance = calculatorEngineGuidance(v.value.Availability.Status)
	s.Path = v.value.Availability.Path
	s.Version = "Runtime version: unknown."
	if version := v.value.Availability.BuildVersion; version != "" {
		s.Version += " Bridge built with libqalculate headers " + version + "."
	}
	s.Diagnostics = strings.Join([]string{
		"Status: " + s.Status,
		"Managed library path: " + s.Path,
		s.Version,
		"Guidance: " + s.Guidance,
		"Details: " + v.value.Availability.Detail,
		"Note: A loaded calculator engine can remain available after its system package is removed.",
	}, "\n")
	if v.currency != nil {
		state := v.currency.State()
		s.Interval = state.Interval
		s.RefreshBusy = state.Pending || v.refreshDone != nil
		v.value.RefreshBusy = s.RefreshBusy
		s.Sources = nil
		freshness := state.Sources
		if len(v.rateSources) > 0 {
			freshness = v.currency.StateForSources(v.rateSources)
		}
		sort.Slice(freshness, func(i, j int) bool { return freshness[i].Index < freshness[j].Index })
		for _, source := range freshness {
			label := currencySourceLabel(source.Index)
			status := "No data"
			if source.Fresh {
				status = "Up to date"
			} else if source.Stale {
				status = "Out of date"
			} else if source.Unknown {
				status = "No data"
			}
			if source.Error != "" {
				status = "Update failed"
			}
			s.Sources = append(s.Sources, calculatorSettingsSource{
				Index: source.Index, Label: label, Quote: calculatorDisplayDate(source.QuoteTime, true),
				Checked:   calculatorDisplayDate(source.CheckedAt, false),
				Available: calculatorDisplayDate(source.AvailableAt, false),
				Error:     source.Error, Pending: source.Pending, Status: status,
				Attempted: calculatorDisplayDate(state.LastAttempt, false),
			})
		}
		s.RatesStatus = calculatorRatesSummary(freshness, state.Pending || v.refreshDone != nil,
			state.LastError, time.Now())
	}
	v.publish()
}

func calculatorRatesSummary(
	sources []calculator.CurrencyFreshness, pending bool, lastError string, now time.Time,
) string {
	var lastSuccess time.Time
	partialHistory := false
	stale := false
	failed := lastError != ""
	for _, source := range sources {
		if source.CheckedAt.IsZero() {
			partialHistory = true
		} else if lastSuccess.IsZero() || source.CheckedAt.Before(lastSuccess) {
			lastSuccess = source.CheckedAt
		}
		stale = stale || source.Stale
		failed = failed || source.Error != ""
	}
	var message string
	switch {
	case pending:
		message = "Updating exchange rates…"
	case failed:
		message = "Could not update exchange rates."
	case stale:
		message = "Exchange rates may be out of date."
	case lastSuccess.IsZero():
		message = "Exchange rates have not been updated yet."
	case partialHistory:
		message = "Some exchange rates have not been updated yet."
	}
	if !lastSuccess.IsZero() {
		label := "Last updated: "
		if partialHistory {
			label = "Last successful source update: "
		}
		if message != "" {
			message += "\n"
		}
		message += label + calculatorLocalDateTime(lastSuccess, now)
	}
	return message
}

func calculatorLocalDateTime(value, now time.Time) string {
	local, current := value.Local(), now.Local()
	if local.Year() == current.Year() && local.YearDay() == current.YearDay() {
		return "Today, " + local.Format("15:04")
	}
	yesterday := current.AddDate(0, 0, -1)
	if local.Year() == yesterday.Year() && local.YearDay() == yesterday.YearDay() {
		return "Yesterday, " + local.Format("15:04")
	}
	return local.Format("Jan 2, 2006, 15:04")
}

func calculatorDisplayDate(value time.Time, dateOnly bool) string {
	if value.IsZero() {
		return "unknown"
	}
	if dateOnly {
		return value.Format("Jan 2, 2006")
	}
	return value.Local().Format("Jan 2, 2006, 15:04")
}

func calculatorEngineGuidance(status calculator.Status) string {
	switch status {
	case calculator.MissingDependency:
		return "Install the system libqalculate runtime and data packages, then try again."
	case calculator.CacheFailure:
		return "Check free disk space and access to the application cache, then try again."
	case calculator.LoadFailure:
		return "Check the system libqalculate dependencies and library access. See diagnostics for details."
	case calculator.IncompatibleABI, calculator.VersionMismatch:
		return "Install matching versions of runix and the system libqalculate packages."
	case calculator.Definitions:
		return "Install the matching libqalculate data package, then try again."
	case calculator.Initialization:
		return "Check the system libqalculate runtime and data packages, then try again."
	default:
		return ""
	}
}

func (v *calculatorView) settingsCommand(c calculatorCommand) bool {
	if c.Action == "settings-active" {
		v.settingsActive = c.Active
		if c.Active && !v.value.Settings.Busy && !v.value.Settings.RefreshBusy {
			v.probe()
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
		v.probe()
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
		v.publisher.Create(notifications.Message{
			Source: "calculator", Group: "settings", Severity: notifications.Error,
			Title: summary, SessionDetails: err.Error(), Actions: currencySettingsAction(),
		})
	}
}

func (v *calculatorView) probe() {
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
			if availability.Status == calculator.Available {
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
