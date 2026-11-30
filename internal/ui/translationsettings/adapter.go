// Package translationsettings adapts committed translation preferences to QML.
package translationsettings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/choices"
	"runix/internal/confirmation"
	"runix/internal/networksettings"
	"runix/internal/translation"
	"runix/internal/ui/choiceview"
)

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
)

type providerRow struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	Admitted        bool   `json:"admitted"`
	Available       bool   `json:"available"`
	ConsentRequired bool   `json:"consent_required"`
	Reason          string `json:"reason"`
	Admission       string `json:"admission"`
	LastCheck       string `json:"last_check"`
	TermsURL        string `json:"terms_url"`
	PrivacyURL      string `json:"privacy_url"`
	EffectiveRoute  string `json:"effective_route"`
	Experimental    bool   `json:"experimental"`
	Cloud           bool   `json:"cloud"`
}

type languageChoice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Code      string `json:"code"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

type languageCatalog struct {
	Source      string                `json:"sourceLanguage"`
	Preferred   string                `json:"targetLanguage"`
	Reverse     string                `json:"reverseTargetLanguage"`
	AutoReverse bool                  `json:"autoReverse"`
	Choices     languageChoiceCatalog `json:"choices"`
}

type languageChoiceCatalog struct {
	Source    []languageChoice `json:"source"`
	Preferred []languageChoice `json:"preferred"`
	Reverse   []languageChoice `json:"reverse"`
}

type snapshot struct {
	Revision        uint64          `json:"revision"`
	Busy            bool            `json:"busy"`
	Providers       []providerRow   `json:"providers"`
	DefaultProvider string          `json:"default_provider"`
	AutoTranslate   bool            `json:"auto_translate"`
	Languages       languageCatalog `json:"languages"`
	CloudEnabled    bool            `json:"cloud_enabled"`
	Integration     struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
	} `json:"integration"`
	Error         string `json:"error"`
	LanguageSaved uint64 `json:"language_saved"`
}

type command struct {
	Action                string `json:"action"`
	Revision              uint64 `json:"revision"`
	Provider              string `json:"provider"`
	Enabled               bool   `json:"enabled"`
	Replacement           string `json:"replacement"`
	AutoTranslate         bool   `json:"autoTranslate"`
	CloudEnabled          bool   `json:"cloudEnabled"`
	SourceLanguage        string `json:"sourceLanguage"`
	TargetLanguage        string `json:"targetLanguage"`
	ReverseTargetLanguage string `json:"reverseTargetLanguage"`
	AutoReverse           bool   `json:"autoReverse"`
}

var errDefaultProviderReplacement = errors.New("default provider requires an enabled replacement")

// Adapter owns the settings model, catalog choices and consent workers. Stop before engine teardown.
type Adapter struct {
	service                *translation.Service
	confirmations          *confirmation.Service
	network                *networksettings.Manager
	model                  *qt.QAbstractListModel
	encoded                string
	providers              *choiceview.Adapter
	sources                *choiceview.Adapter
	preferred              *choiceview.Adapter
	reverse                *choiceview.Adapter
	ctx                    context.Context
	cancel                 context.CancelFunc
	stopped                bool
	busy                   bool
	errorText              string
	languageSaved          uint64
	workers                sync.WaitGroup
	stopOnce               sync.Once
	stop                   chan struct{}
	unsubscribeTranslation func()
	unsubscribeNetwork     func()
	providerItems          []choices.Item
	sourceItems            []choices.Item
	preferredItems         []choices.Item
	reverseItems           []choices.Item
}

// Install exposes translationSettingsState and searchable, verified choice catalogs.
func Install(engine *qml.QQmlApplicationEngine, service *translation.Service,
	confirmations *confirmation.Service, network *networksettings.Manager,
) (*Adapter, error) {
	if engine == nil || service == nil || network == nil {
		return nil, fmt.Errorf("translation settings requires an engine and domain services")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &Adapter{
		service: service, confirmations: confirmations, network: network,
		ctx: ctx, cancel: cancel, model: qt.NewQAbstractListModel(), stop: make(chan struct{}),
	}
	runtime.SetFinalizer(a.model, nil)
	a.model.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent != nil && parent.IsValid() {
			return 0
		}
		return 1
	})
	a.model.OnRoleNames(func(_ func() map[int][]byte) map[int][]byte {
		return map[int][]byte{snapshotRole: []byte("snapshot"), commandRole: []byte("command")}
	})
	a.model.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if index == nil || !index.IsValid() || index.Row() != 0 || role != snapshotRole {
			return qt.NewQVariant()
		}
		return qt.NewQVariant14(a.encoded)
	})
	a.model.OnFlags(func(super func(*qt.QModelIndex) qt.ItemFlag, index *qt.QModelIndex) qt.ItemFlag {
		return super(index) | qt.ItemIsEditable
	})
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool,
		index *qt.QModelIndex, value *qt.QVariant, role int,
	) bool {
		if a.stopped || index == nil || !index.IsValid() || index.Row() != 0 || role != commandRole {
			return false
		}
		var request command
		if json.Unmarshal([]byte(value.ToString()), &request) != nil {
			return false
		}
		a.dispatch(request)
		return true
	})
	engine.RootContext().SetContextProperty("translationSettingsState", a.model.QObject)
	var err error
	installChoice := func(name string, items []choices.Item) (*choiceview.Adapter, error) {
		return choiceview.Install(engine, name, items, func(choices.Item) {})
	}
	initialSettings := service.Snapshot().Settings
	if a.providers, err = installChoice(
		"translationSettingsProviderChoices", a.providerChoices(initialSettings),
	); err != nil {
		a.Delete()
		return nil, err
	}
	if a.sources, err = installChoice("translationSettingsSourceChoices", nil); err != nil {
		a.Delete()
		return nil, err
	}
	if a.preferred, err = installChoice("translationSettingsPreferredChoices", nil); err != nil {
		a.Delete()
		return nil, err
	}
	if a.reverse, err = installChoice("translationSettingsReverseChoices", nil); err != nil {
		a.Delete()
		return nil, err
	}
	changes, cancelTranslation := service.Subscribe()
	networkChanges, cancelNetwork := network.SubscribeConfig()
	a.unsubscribeTranslation, a.unsubscribeNetwork = cancelTranslation, cancelNetwork
	a.refresh()
	a.workers.Add(1)
	go a.watch(changes, networkChanges)
	return a, nil
}

func (a *Adapter) providerChoices(settings translation.Settings) []choices.Item {
	items := make([]choices.Item, 0)
	foundDefault := false
	for _, provider := range translation.Providers() {
		available := provider.Admitted && provider.UnavailableReason == ""
		reason := provider.UnavailableReason
		if !available && reason == "" {
			reason = "This provider has not passed admission."
		}
		if available && !slices.Contains(settings.EnabledProviders, provider.ID) {
			reason = "Enable this provider before choosing it as the default."
		}
		foundDefault = foundDefault || provider.ID == settings.DefaultProvider
		items = append(items, choices.Item{
			ID: provider.ID, Name: provider.Name, Code: provider.ID,
			Group: "Translation providers", Reason: reason,
			Available: available && slices.Contains(settings.EnabledProviders, provider.ID),
		})
	}
	if settings.DefaultProvider != "" && !foundDefault {
		items = append(items, choices.Item{
			ID: settings.DefaultProvider, Name: settings.DefaultProvider,
			Code: settings.DefaultProvider, Group: "Translation providers",
			Reason: "This saved provider is no longer available.", Available: false,
		})
	}
	return items
}

type languageItems struct {
	source    []choices.Item
	preferred []choices.Item
	reverse   []choices.Item
}

func (a *Adapter) languageChoices(settings translation.Settings) languageItems {
	var provider translation.Provider
	for _, item := range translation.Providers() {
		if item.ID == settings.DefaultProvider {
			provider = item
			break
		}
	}
	source := translation.LanguageDefaultChoices(provider, true)
	preferred := translation.LanguageDefaultChoices(provider, false)
	reverse := translation.LanguageDefaultChoices(provider, false)
	retain := func(items []choices.Item, value string) []choices.Item {
		if value == "" {
			return items
		}
		for _, item := range items {
			if item.ID == value {
				return items
			}
		}
		return append(items, choices.Item{
			ID: value, Name: value, Code: value,
			Reason: "Saved language is not available for this provider.", Available: false,
		})
	}
	return languageItems{
		source: retain(source, settings.Source), preferred: retain(preferred, settings.Target),
		reverse: retain(reverse, settings.ReverseTarget),
	}
}

func projectLanguageChoices(items []choices.Item) []languageChoice {
	rows := make([]languageChoice, 0, len(items))
	for _, item := range items {
		rows = append(rows, languageChoice{
			ID: item.ID, Name: item.Name, Code: item.Code,
			Available: item.Available, Reason: item.Reason,
		})
	}
	return rows
}

func effectiveRoute(provider translation.Provider, mode string) string {
	if provider.Route == translation.RouteDirect {
		return "Direct (ignores proxy)"
	}
	var label string
	switch mode {
	case "system":
		label = "From environment"
	case "direct":
		label = "No proxy"
	case "custom":
		label = "Custom proxy"
	default:
		label = "Unknown"
	}
	return "Application network setting (" + label + ")"
}

func choicesEqual(a, b []choices.Item) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Name != b[i].Name || a[i].Code != b[i].Code ||
			a[i].Group != b[i].Group || a[i].Reason != b[i].Reason || a[i].Available != b[i].Available ||
			!slices.Equal(a[i].Terms, b[i].Terms) {
			return false
		}
	}
	return true
}

func (a *Adapter) makeSnapshot(current translation.Snapshot, mode string, catalog languageItems) snapshot {
	settings := current.Settings
	result := snapshot{
		Revision: current.Revision, Busy: a.busy, DefaultProvider: settings.DefaultProvider,
		AutoTranslate: settings.AutoTranslate, CloudEnabled: settings.CloudEnabled, Error: a.errorText,
		LanguageSaved: a.languageSaved, Languages: languageCatalog{
			Source: settings.Source, Preferred: settings.Target,
			Reverse: settings.ReverseTarget, AutoReverse: settings.AutoReverse,
			Choices: languageChoiceCatalog{
				Source:    projectLanguageChoices(catalog.source),
				Preferred: projectLanguageChoices(catalog.preferred),
				Reverse:   projectLanguageChoices(catalog.reverse),
			},
		},
	}
	result.Integration.Available = false
	result.Integration.Reason = "Selection and paste-back are not available. Copy text and paste it into Translation."
	for _, provider := range translation.Providers() {
		enabled := slices.Contains(settings.EnabledProviders, provider.ID)
		accepted := settings.AcceptedProviderNotices[provider.ID] == provider.NoticeVersion
		available := provider.Admitted && provider.UnavailableReason == ""
		admission := "Not admitted. Settings did not run a live check."
		if provider.Admitted {
			admission = "Admitted for verified language pairs. Settings did not run a live check."
		}
		result.Providers = append(result.Providers, providerRow{
			ID: provider.ID, Name: provider.Name,
			Enabled: enabled, Admitted: provider.Admitted, Available: available,
			ConsentRequired: available && !accepted,
			Reason:          provider.UnavailableReason, Admission: admission, LastCheck: "No saved live check",
			TermsURL: provider.TermsURL, PrivacyURL: provider.PrivacyURL,
			EffectiveRoute: effectiveRoute(provider, mode),
			Experimental:   provider.Experimental, Cloud: provider.Cloud,
		})
	}
	return result
}

func (a *Adapter) refresh() {
	if a.stopped {
		return
	}
	current := a.service.Snapshot()
	settings := current.Settings
	mode := a.network.ModeSnapshot()
	catalog := a.languageChoices(settings)
	state := a.makeSnapshot(current, mode, catalog)
	encoded, err := json.Marshal(state)
	if err != nil {
		a.errorText = "Could not display translation settings."
		return
	}
	a.encoded = string(encoded)
	replaceChoices := func(adapter *choiceview.Adapter, previous *[]choices.Item, next []choices.Item) {
		if adapter == nil || choicesEqual(*previous, next) {
			return
		}
		adapter.Replace(next)
		*previous = next
	}
	replaceChoices(a.providers, &a.providerItems, a.providerChoices(settings))
	replaceChoices(a.sources, &a.sourceItems, catalog.source)
	replaceChoices(a.preferred, &a.preferredItems, catalog.preferred)
	replaceChoices(a.reverse, &a.reverseItems, catalog.reverse)
	parent := qt.NewQModelIndex()
	runtime.SetFinalizer(parent, nil)
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func (a *Adapter) watch(translationChanges, networkChanges <-chan struct{}) {
	defer a.workers.Done()
	for {
		select {
		case <-a.stop:
			return
		case _, ok := <-translationChanges:
			if !ok {
				translationChanges = nil
				continue
			}
		case _, ok := <-networkChanges:
			if !ok {
				networkChanges = nil
				continue
			}
		}
		finished := make(chan struct{})
		mainthread.Start(func() {
			if !a.stopped {
				a.refresh()
			}
			close(finished)
		})
		select {
		case <-a.stop:
			return
		case <-finished:
		}
	}
}

func (a *Adapter) dispatch(request command) {
	if a.stopped || a.busy {
		return
	}
	a.busy = true
	a.errorText = ""
	a.refresh()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		var err error
		languageSaved := false
		switch request.Action {
		case "set_default":
			err = a.service.SaveProviderDefault(request.Revision, request.Provider)
		case "set_auto_translate":
			err = a.service.SaveAutoTranslate(request.Revision, request.AutoTranslate)
		case "set_provider_enabled":
			err = a.service.SetProviderEnabled(request.Revision, request.Provider, request.Enabled, request.Replacement)
			if errors.Is(err, translation.ErrConsent) && !request.Enabled {
				current := a.service.Snapshot()
				if current.Revision == request.Revision && current.Settings.DefaultProvider == request.Provider {
					err = errDefaultProviderReplacement
				}
			}
		case "set_cloud_enabled":
			if request.CloudEnabled {
				err = a.service.SetCloudEnabled(request.Revision, true)
				if errors.Is(err, translation.ErrConsent) {
					err = a.confirm(request)
				}
			} else {
				err = a.service.SetCloudEnabled(request.Revision, false)
			}
		case "submit_languages":
			err = a.service.SaveLanguageDefaults(request.Revision, translation.LanguageDefaults{
				Source: request.SourceLanguage, Target: request.TargetLanguage,
				ReverseTarget: request.ReverseTargetLanguage, AutoReverse: request.AutoReverse,
			})
			languageSaved = err == nil
		case "consent":
			err = a.confirm(request)
		default:
			err = errors.New("unknown translation settings action")
		}
		mainthread.Start(func() {
			if a.stopped {
				return
			}
			a.busy = false
			if err != nil && !errors.Is(err, translation.ErrConsent) {
				a.errorText = safeError(err)
			}
			if languageSaved && err == nil {
				a.languageSaved++
			}
			a.refresh()
		})
	}()
}

func (a *Adapter) confirm(request command) error {
	if a.confirmations == nil {
		return errors.New("confirmation is unavailable")
	}
	if a.service.Snapshot().Revision != request.Revision {
		return translation.ErrStaleIntent
	}
	if strings.TrimSpace(request.Provider) == "" && !request.CloudEnabled {
		return errors.New("cloud consent target is missing")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	intent := a.service.NewIntent(ctx)
	defer intent.Cancel()
	var consent *translation.Consent
	var err error
	if strings.TrimSpace(request.Provider) == "" {
		consent, err = a.service.RequireCloudConsent(intent)
	} else {
		consent, err = a.service.RequireConsent(intent, []string{request.Provider}, false)
	}
	if err != nil {
		return err
	}
	ticket, err := a.confirmations.Submit(consent.Context(), consent.Confirmation("Translation Settings"))
	if err != nil {
		return err
	}
	var outcome confirmation.Outcome
	select {
	case outcome = <-ticket.Result:
	case <-ctx.Done():
		return context.Canceled
	}
	_, err = a.service.Resolve(consent, outcome)
	return err
}

func safeError(err error) string {
	switch {
	case errors.Is(err, translation.ErrSave):
		return "Could not save translation settings. Check storage access and try again."
	case errors.Is(err, translation.ErrStaleIntent):
		return "Translation settings changed elsewhere. Review the current values and try again."
	case errors.Is(err, errDefaultProviderReplacement):
		return "Choose an enabled replacement before disabling the default provider."
	case errors.Is(err, translation.ErrConsent):
		return "Confirmation was cancelled. No settings were changed."
	default:
		return err.Error()
	}
}

// Stop rejects commands, unsubscribes and joins all adapter workers before teardown.
func (a *Adapter) Stop() {
	a.stopOnce.Do(func() {
		a.stopped = true
		a.cancel()
		close(a.stop)
		if a.unsubscribeTranslation != nil {
			a.unsubscribeTranslation()
		}
		if a.unsubscribeNetwork != nil {
			a.unsubscribeNetwork()
		}
	})
	a.workers.Wait()
	if a.providers != nil {
		a.providers.Stop()
	}
	if a.sources != nil {
		a.sources.Stop()
	}
	if a.preferred != nil {
		a.preferred.Stop()
	}
	if a.reverse != nil {
		a.reverse.Stop()
	}
}

// Delete releases adapter models after QML consumers are destroyed.
func (a *Adapter) Delete() {
	a.Stop()
	if a.reverse != nil {
		a.reverse.Delete()
	}
	if a.preferred != nil {
		a.preferred.Delete()
	}
	if a.sources != nil {
		a.sources.Delete()
	}
	if a.providers != nil {
		a.providers.Delete()
	}
	runtime.SetFinalizer(a.model, nil)
	a.model.Delete()
}
