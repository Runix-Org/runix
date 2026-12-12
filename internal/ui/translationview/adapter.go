// Package translationview adapts the private in-memory translation session to QML.
package translationview

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"github.com/mappu/miqt/qt6/qml"
	"runix/internal/choices"
	"runix/internal/notifications"
	"runix/internal/translation"
	"runix/internal/translationlanguage"
	"runix/internal/ui/choiceview"
)

const (
	snapshotRole = int(qt.UserRole) + 1 + iota
	commandRole
)

type action struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Enabled  bool   `json:"enabled"`
	Busy     bool   `json:"busy"`
	Shortcut string `json:"shortcut"`
}

type snapshot struct {
	ContextKey         string            `json:"contextKey"`
	Active             bool              `json:"active"`
	Source             string            `json:"source"`
	Preedit            bool              `json:"preedit"`
	Provider           string            `json:"provider"`
	ProviderName       string            `json:"providerName"`
	RouteLabel         string            `json:"routeLabel"`
	RouteReason        string            `json:"routeReason"`
	SourceChoice       string            `json:"sourceChoice"`
	TargetChoice       string            `json:"targetChoice"`
	SourceMode         string            `json:"sourceMode"`
	TargetMode         string            `json:"targetMode"`
	EffectiveTarget    string            `json:"effectiveTarget"`
	AutoTranslate      bool              `json:"autoTranslate"`
	State              string            `json:"state"`
	Result             string            `json:"result"`
	ResultStale        bool              `json:"resultStale"`
	ResultPreliminary  bool              `json:"resultPreliminary"`
	ResultProvider     string            `json:"resultProvider"`
	ActualSource       string            `json:"actualSource"`
	ActualTarget       string            `json:"actualTarget"`
	UnknownSource      bool              `json:"unknownSource"`
	UnchangedWarning   bool              `json:"unchangedWarning"`
	CanCopy            bool              `json:"canCopy"`
	CanCompare         bool              `json:"canCompare"`
	CanSwap            bool              `json:"canSwap"`
	DetectedSource     string            `json:"detectedSource"`
	LanguageNames      map[string]string `json:"languageNames"`
	Status             string            `json:"status"`
	Error              string            `json:"error"`
	SwapReason         string            `json:"swapReason"`
	Actions            []action          `json:"actions"`
	Comparison         comparisonState   `json:"comparison"`
	SelectedRecipients []string          `json:"selectedRecipients"`
	CodePoints         int               `json:"codePoints"`
	CodePointLimit     int               `json:"codePointLimit"`
	Effect             string            `json:"effect"`
	EffectSequence     string            `json:"effectSequence"`
	EffectContextKey   string            `json:"effectContextKey"`
}

type comparisonState struct {
	Run   uint64             `json:"run"`
	Items []comparisonResult `json:"items"`
}

type comparisonResult struct {
	Provider    string `json:"provider"`
	State       string `json:"state"`
	Text        string `json:"text"`
	Source      string `json:"source"`
	Target      string `json:"target"`
	Error       string `json:"error"`
	RouteLabel  string `json:"routeLabel"`
	RouteReason string `json:"routeReason"`
}

type command struct {
	Action     string   `json:"action"`
	ContextKey string   `json:"contextKey"`
	Text       string   `json:"text"`
	Preedit    bool     `json:"preedit"`
	Value      string   `json:"value"`
	Recipients []string `json:"recipients"`
	Run        uint64   `json:"run"`
	Provider   string   `json:"provider"`
}

// Adapter owns one private Session and GUI-thread models. Stop before engine teardown.
type Adapter struct {
	session             *translation.Session
	service             *translation.Service
	publisher           notifications.Publisher
	model               *qt.QAbstractListModel
	encoded             string
	providers           *choiceview.Adapter
	sources             *choiceview.Adapter
	targets             *choiceview.Adapter
	comparisonChoices   *choiceview.Adapter
	selectedRecipients  []string
	comparisonChoiceKey string
	stopped             bool
	workers             sync.WaitGroup
	stopOnce            sync.Once
	uiError             string
	deliveryPending     atomic.Bool
	stopSignal          chan struct{}
	savingDefaults      bool
	effect              string
	effectContextKey    string
	catalogRevision     uint64
	choiceProvider      string
	providerName        string
	codePointLimit      int
	effectSequence      uint64
	notifiedFailure     translation.SessionIdentity
	enabledProviders    []string
}

// Install exposes translationState and the three searchable choice catalogs.
func Install(engine *qml.QQmlApplicationEngine, service *translation.Service,
	publisher notifications.Publisher,
) (*Adapter, error) {
	if engine == nil || service == nil {
		return nil, fmt.Errorf("translation view requires an engine and service")
	}
	a := &Adapter{
		service: service, session: translation.NewSession(service), publisher: publisher,
		model: qt.NewQAbstractListModel(), stopSignal: make(chan struct{}),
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
	a.model.OnSetData(func(_ func(*qt.QModelIndex, *qt.QVariant, int) bool, index *qt.QModelIndex,
		value *qt.QVariant, role int,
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
	engine.RootContext().SetContextProperty("translationState", a.model.QObject)
	var err error
	a.providers, err = choiceview.Install(
		engine, "translateProviderChoices", nil,
		func(item choices.Item) { a.chooseProvider(item.ID) },
	)
	if err != nil {
		a.session.Close()
		a.model.Delete()
		return nil, err
	}
	a.sources, err = choiceview.Install(engine, "translateSourceChoices", nil, func(item choices.Item) {
		a.chooseLanguage(true, item.ID)
	})
	if err != nil {
		a.providers.Stop()
		a.providers.Delete()
		a.session.Close()
		a.model.Delete()
		return nil, err
	}
	a.targets, err = choiceview.Install(engine, "translateTargetChoices", nil, func(item choices.Item) {
		a.chooseLanguage(false, item.ID)
	})
	if err != nil {
		a.sources.Stop()
		a.sources.Delete()
		a.providers.Stop()
		a.providers.Delete()
		a.session.Close()
		a.model.Delete()
		return nil, err
	}
	a.comparisonChoices, err = choiceview.Install(engine, "translateComparisonChoices", nil, func(item choices.Item) {
		a.toggleComparisonRecipient(item.ID)
	})
	if err != nil {
		a.targets.Stop()
		a.targets.Delete()
		a.sources.Stop()
		a.sources.Delete()
		a.providers.Stop()
		a.providers.Delete()
		a.session.Close()
		a.model.Delete()
		return nil, err
	}
	a.publish()
	a.workers.Add(1)
	go a.watch()
	return a, nil
}

func identityKey(identity translation.SessionIdentity) string {
	return strconv.FormatUint(identity.Session, 10) + ":" +
		strconv.FormatUint(identity.Revision, 10) + ":" + strconv.FormatUint(identity.Operation, 10)
}

func parseIdentity(key string) (translation.SessionIdentity, bool) {
	sessionPart, remainder, ok := strings.Cut(key, ":")
	if !ok {
		return translation.SessionIdentity{}, false
	}
	revisionPart, operationPart, ok := strings.Cut(remainder, ":")
	if !ok || strings.Contains(operationPart, ":") {
		return translation.SessionIdentity{}, false
	}
	session, sessionErr := strconv.ParseUint(sessionPart, 10, 64)
	revision, revisionErr := strconv.ParseUint(revisionPart, 10, 64)
	operation, operationErr := strconv.ParseUint(operationPart, 10, 64)
	if sessionErr != nil || revisionErr != nil || operationErr != nil {
		return translation.SessionIdentity{}, false
	}
	return translation.SessionIdentity{Session: session, Revision: revision, Operation: operation}, true
}

func (a *Adapter) watch() {
	defer a.workers.Done()
	for {
		select {
		case <-a.session.Changes():
			if a.deliveryPending.CompareAndSwap(false, true) {
				mainthread.Start(func() {
					a.deliveryPending.Store(false)
					if !a.stopped {
						if revision := a.service.Snapshot().CatalogRevision; revision != a.catalogRevision ||
							a.session.View().Choices.Provider != a.choiceProvider {
							a.catalogRevision = revision
							a.refreshChoices()
						} else if !slices.Equal(a.enabledProviders, a.service.Snapshot().Settings.EnabledProviders) {
							a.refreshProviderChoices()
						}
						a.publish()
					}
				})
			}
		case <-a.stopSignal:
			return
		}
	}
}

func languageNames(codes ...string) map[string]string {
	names := make(map[string]string, len(codes))
	for _, code := range codes {
		if language, ok := translationlanguage.Lookup(code); ok {
			names[code] = language.Name
		}
	}
	return names
}

func (a *Adapter) publish() {
	if a.stopped {
		return
	}
	v := a.session.View()
	if a.publisher != nil && v.Active && v.State == translation.Failed && v.Failure != nil &&
		a.notifiedFailure != v.Identity {
		a.notifiedFailure = v.Identity
		a.publisher.Create(notifications.Message{
			Source: "translation", Group: "result", Severity: notifications.Error,
			Title: "Could not translate text", SessionDetails: v.Failure.Error(),
			Persistence: notifications.Ephemeral,
		})
	}
	c := v.Choices
	s := snapshot{
		ContextKey: identityKey(v.Identity), Active: v.Active, Source: v.Source,
		CodePoints: utf8.RuneCountInString(v.Source), CodePointLimit: a.codePointLimit, Preedit: v.Preedit,
		ProviderName: a.providerName,
		Provider:     c.Provider, SourceChoice: c.Source, TargetChoice: c.Target,
		SourceMode: sourceMode(c.Source), TargetMode: targetMode(c.Target), EffectiveTarget: v.EffectiveTarget,
		AutoTranslate: c.AutoTranslate,
		State:         string(v.State), Result: v.Result.Text,
		ResultStale: v.ResultStale, ResultPreliminary: v.ResultPreliminary,
		ResultProvider: v.Result.Provider,
		ActualSource:   v.Result.Source, ActualTarget: v.Result.Target,
		UnknownSource: v.Result.UnknownSource, UnchangedWarning: v.Result.UnchangedWarning, CanCopy: v.CanCopy,
		CanSwap: v.CanSwap, DetectedSource: v.DetectedSource, SwapReason: v.SwapReason,
		LanguageNames: languageNames(c.Source, c.Target, v.DetectedSource, v.EffectiveTarget,
			v.Result.Source, v.Result.Target),
		CanCompare: v.CanCompare, Comparison: comparisonSnapshot(v.Comparison),
		SelectedRecipients: append([]string(nil), a.selectedRecipients...),
		Actions:            a.actions(v), Effect: a.effect, EffectSequence: strconv.FormatUint(a.effectSequence, 10),
		EffectContextKey: a.effectContextKey,
	}
	if c.Provider != "" {
		status := a.service.RouteStatus(c.Provider)
		s.RouteLabel, s.RouteReason = status.Label, status.Reason
	}
	for i := range s.Comparison.Items {
		status := a.service.RouteStatus(s.Comparison.Items[i].Provider)
		s.Comparison.Items[i].RouteLabel, s.Comparison.Items[i].RouteReason = status.Label, status.Reason
	}
	if a.comparisonChoices != nil {
		items := a.comparisonChoiceItems(v.Identity)
		ids := make([]string, len(items))
		for i := range items {
			ids[i] = items[i].ID
		}
		key := strings.Join(ids, "\x00")
		if key != a.comparisonChoiceKey {
			a.comparisonChoices.Replace(items)
			a.comparisonChoiceKey = key
		}
	}
	if a.uiError != "" {
		s.Error = a.uiError
	}
	s.Status = status(v)
	encoded, _ := json.Marshal(s)
	a.encoded = string(encoded)
	parent := qt.NewQModelIndex()
	runtime.SetFinalizer(parent, nil)
	defer parent.Delete()
	index := a.model.Index(0, 0, parent)
	runtime.SetFinalizer(index, nil)
	defer index.Delete()
	a.model.DataChanged(index, index)
}

func comparisonSnapshot(v translation.ComparisonView) comparisonState {
	state := comparisonState{Run: v.Run, Items: make([]comparisonResult, 0, len(v.Items))}
	for _, item := range v.Items {
		result := comparisonResult{
			Provider: item.Provider, State: string(item.State),
			Text: item.Result.Text, Source: item.Result.Source, Target: item.Result.Target,
		}
		if item.Failure != nil {
			result.Error = item.Failure.Error()
		}
		state.Items = append(state.Items, result)
	}
	return state
}

func (a *Adapter) actions(v translation.SessionView) []action {
	primary := primaryAction(v)
	ready := v.Active && !v.Preedit
	eligibleDefault := false
	settings := a.service.Snapshot().Settings
	for _, provider := range a.service.Providers() {
		if provider.ID == v.Choices.Provider {
			eligibleDefault = provider.Admitted && provider.UnavailableReason == "" &&
				slices.Contains(settings.EnabledProviders, provider.ID)
			break
		}
	}
	return []action{
		primary,
		{ID: "copy", Label: "Copy Translation", Enabled: ready && v.CanCopy, Shortcut: "Ctrl+Shift+C"},
		{ID: "copy-source", Label: "Copy Source Text", Enabled: v.CanCopySource()},
		{ID: "paste-source", Label: "Paste Source Text", Enabled: ready},
		{ID: "clear", Label: "Clear Source Text", Enabled: ready && v.Source != ""},
		{ID: "change-source", Label: "Change Source Language", Enabled: ready, Shortcut: "Ctrl+Shift+P"},
		{ID: "change-target", Label: "Change Target Language", Enabled: ready, Shortcut: "Ctrl+P"},
		{ID: "swap", Label: "Swap Languages", Enabled: ready && v.CanSwap, Shortcut: "Ctrl+S"},
		{ID: "change-provider", Label: "Change Provider", Enabled: ready},
		{
			ID: "compare", Label: "Compare Providers",
			Enabled: ready && v.CanCompare && len(a.session.ComparisonChoices(v.Identity)) > 0,
		},
		{
			ID: "default-provider", Label: "Set Current Provider as Default",
			Enabled: ready && eligibleDefault && !a.savingDefaults, Busy: a.savingDefaults,
		},
		{ID: "open-settings", Label: "Open Translator Settings", Enabled: ready},
	}
}

func primaryAction(v translation.SessionView) action {
	ready := v.Active && !v.Preedit && (v.State == translation.AwaitingInput || v.State == translation.Pending ||
		v.State == translation.Failed || v.State == translation.Ready)
	return action{ID: "primary", Label: "Translate Now", Enabled: ready}
}

func status(v translation.SessionView) string {
	if v.Feedback != "" {
		return v.Feedback
	}
	switch v.State {
	case translation.Idle:
		return ""
	case translation.Disabled:
		if v.Choices.Provider == "" {
			return "No provider is enabled. Open Translator Settings to enable one."
		}
		return "This provider is off. Enable it in Settings to send text."
	case translation.SameLanguage:
		return "Source and target languages match."
	case translation.NoSuitableTarget:
		return "No suitable target is available. Choose a target language or another provider."
	case translation.Invalid:
		if v.Failure != nil {
			return v.Failure.Error()
		}
	}
	return ""
}

func (a *Adapter) dispatch(c command) {
	if a.stopped {
		return
	}
	if c.Action == "open" {
		a.uiError = ""
		a.session.Open(c.Text)
		a.refreshChoices()
		a.publish()
		return
	}
	if c.Action == "end" {
		a.session.End()
		a.publish()
		return
	}
	v := a.session.View()
	identity, ok := parseIdentity(c.ContextKey)
	if !ok || identity != v.Identity || !v.Active {
		return
	}
	if c.Action == "comparison-copy" || c.Action == "comparison-use" || c.Action == "comparison-retry" {
		if v.Comparison.Run == 0 || c.Run != v.Comparison.Run || c.Provider == "" {
			return
		}
	} else if c.Action == "comparison-remove" {
		if !slices.Contains(a.selectedRecipients, c.Value) {
			return
		}
	} else if c.Action != "edit" && c.Action != "provider" && c.Action != "source" && c.Action != "target" {
		allowed := false
		for _, candidate := range a.actions(v) {
			if candidate.ID == c.Action && candidate.Enabled && !candidate.Busy {
				allowed = true
				break
			}
		}
		if !allowed {
			return
		}
	}
	a.uiError = ""
	switch c.Action {
	case "edit":
		a.session.Edit(c.Text, c.Preedit)
	case "primary":
		_ = a.session.TranslateNow(identity)
	case "copy":
		a.copy(identity)
	case "copy-source":
		text, err := a.session.CopySource(identity)
		a.deliverCopy(text, err, identity, "copy-source")
	case "paste-source", "change-provider", "change-source", "change-target", "open-settings":
		a.effect = c.Action
		a.effectContextKey = identityKey(identity)
		a.effectSequence++
	case "default-provider":
		a.saveProviderDefault(identity)
	case "swap":
		_ = a.session.Swap(identity)
	case "clear":
		_ = a.session.Clear(identity)
	case "provider":
		a.chooseProvider(c.Value)
	case "source":
		a.chooseLanguage(true, c.Value)
	case "target":
		a.chooseLanguage(false, c.Value)
	case "compare":
		a.beginComparison(identity, c.Recipients)
	case "comparison-add":
		a.toggleComparisonRecipient(c.Value)
	case "comparison-remove":
		a.removeComparisonRecipient(c.Value)
	case "comparison-copy":
		text, err := a.session.CopyComparison(identity, c.Run, c.Provider)
		if err == nil {
			a.finishCopy(identity, c.Action, writeClipboard(text))
		}
	case "comparison-use":
		_ = a.session.UseComparison(identity, c.Run, c.Provider)
	case "comparison-retry":
		_ = a.session.RetryComparison(identity, c.Run, c.Provider)

	}
	if a.session.View().Identity != identity {
		a.selectedRecipients = nil
	}
	a.publish()
}

func (a *Adapter) comparisonChoiceItems(identity translation.SessionIdentity) []choices.Item {
	providers := a.session.ComparisonChoices(identity)
	items := make([]choices.Item, 0, len(providers))
	for _, provider := range providers {
		items = append(items, choices.Item{ID: provider.ID, Name: provider.Name, Code: provider.ID, Available: true})
	}
	return items
}

func (a *Adapter) toggleComparisonRecipient(id string) {
	for i, selected := range a.selectedRecipients {
		if selected == id {
			a.selectedRecipients = append(a.selectedRecipients[:i], a.selectedRecipients[i+1:]...)
			a.publish()
			return
		}
	}
	if len(a.selectedRecipients) < 2 {
		for _, provider := range a.session.ComparisonChoices(a.session.View().Identity) {
			if provider.ID == id {
				a.selectedRecipients = append(a.selectedRecipients, id)
				break
			}
		}
	}
	a.publish()
}

func (a *Adapter) removeComparisonRecipient(id string) {
	for i, selected := range a.selectedRecipients {
		if selected == id {
			a.selectedRecipients = append(a.selectedRecipients[:i], a.selectedRecipients[i+1:]...)
			break
		}
	}
	a.publish()
}

func (a *Adapter) beginComparison(identity translation.SessionIdentity, recipients []string) {
	if len(recipients) == 0 || len(recipients) > 2 {
		return
	}
	capturedRecipients := append([]string(nil), recipients...)
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := <-a.session.BeginComparison(identity, capturedRecipients)
		mainthread.Start(func() {
			if !a.stopped && a.session.View().Identity == identity && err != nil &&
				!errors.Is(err, translation.ErrStaleIntent) && !errors.Is(err, translation.ErrDisabled) {
				a.inlineError(err)
			}
			if !a.stopped {
				a.publish()
			}
		})
	}()
}

func (a *Adapter) saveProviderDefault(identity translation.SessionIdentity) {
	a.savingDefaults = true
	reply := a.session.SaveProviderDefault(identity)
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		err := <-reply
		mainthread.Start(func() {
			if a.stopped {
				return
			}
			a.savingDefaults = false
			if a.session.View().Identity.Session == identity.Session {
				if err != nil {
					a.reportError("Could not save translation defaults. Try again.")
				} else if a.publisher != nil {
					a.publisher.Create(notifications.Message{
						Source: "translation", Group: "defaults", Severity: notifications.Success,
						Title: "Saved translation defaults", Persistence: notifications.Ephemeral,
					})
				}
			}
			a.publish()
		})
	}()
}

func (a *Adapter) chooseProvider(id string) {
	v := a.session.View()
	c := v.Choices
	c.Provider = id
	a.session.Choose(c)
	a.refreshChoices()
	a.publish()
}

func (a *Adapter) chooseLanguage(source bool, id string) {
	v := a.session.View()
	c := v.Choices
	if source {
		c.Source = id
	} else {
		c.Target = id
	}
	a.session.Choose(c)
	a.refreshChoices()
	a.publish()
}

func sourceMode(choice string) string {
	if choice == "auto" {
		return "auto"
	}
	return "explicit"
}

func targetMode(choice string) string {
	if choice == "automatic" {
		return "automatic"
	}
	return "explicit"
}

func (a *Adapter) refreshProviderChoices() {
	if a.providers == nil {
		return
	}
	items := translation.ProviderChoices(a.service.Providers())
	enabled := a.service.Snapshot().Settings.EnabledProviders
	a.enabledProviders = enabled
	items = slices.DeleteFunc(items, func(item choices.Item) bool {
		return !slices.Contains(enabled, item.ID)
	})
	a.providers.Replace(items)
}

func (a *Adapter) refreshChoices() {
	a.refreshProviderChoices()
	v := a.session.View()
	a.choiceProvider = v.Choices.Provider
	var provider translation.Provider
	for _, p := range a.service.Providers() {
		if p.ID == v.Choices.Provider {
			provider = p
			break
		}
	}
	a.providerName, a.codePointLimit = provider.Name, provider.MaxCodePoints
	a.sources.Replace(translation.SessionLanguageChoices(provider, true, v.PreferredLanguages, v.Choices.Source))
	a.targets.Replace(translation.SessionLanguageChoices(provider, false, v.PreferredLanguages, v.Choices.Target))
}

func (a *Adapter) copy(identity translation.SessionIdentity) {
	text, err := a.session.CopyTranslation(identity)
	a.deliverCopy(text, err, identity, "copy")
}

func (a *Adapter) deliverCopy(text string, err error, identity translation.SessionIdentity, field string) {
	if err == nil {
		a.finishCopy(identity, field, writeClipboard(text))
	}
}

// Qt's SetText has no return value. Confirm ownership without reading clipboard contents.
func writeClipboard(text string) bool {
	clipboard := qt.QGuiApplication_Clipboard()
	if clipboard == nil {
		return false
	}
	clipboard.SetText(text)
	return clipboard.OwnsClipboard()
}

func (a *Adapter) finishCopy(identity translation.SessionIdentity, field string, confirmed bool) {
	if a.stopped || a.session.View().Identity != identity {
		return
	}
	if field != "comparison-copy" {
		a.effect = field + "-failed"
		if confirmed {
			a.effect = field + "-ok"
		}
		a.effectContextKey = identityKey(identity)
		a.effectSequence++
	}
	if !confirmed {
		a.reportError("Could not copy the text. Try again.")
		return
	}
	if a.publisher != nil {
		notice := copiedTranslationNotice()
		if field == "copy-source" {
			notice.Title = "Source text copied"
		}
		a.publisher.Create(notice)
	}
}

func copiedTranslationNotice() notifications.Message {
	return notifications.Message{
		Source: "translation", Group: "copy", Severity: notifications.Success,
		Title: "Translation copied", Persistence: notifications.Ephemeral,
	}
}

func (a *Adapter) inlineError(_ error) {
	a.reportError("Could not translate the text. Try again.")
	a.publish()
}

func (a *Adapter) reportError(message string) {
	a.uiError = message
	if a.publisher != nil {
		a.publisher.Create(notifications.Message{
			Source: "translation", Group: "action", Severity: notifications.Error,
			Title: message, Persistence: notifications.Ephemeral,
		})
	}
}

// Stop cancels and joins the session and all asynchronous UI-owned work before engine teardown.
func (a *Adapter) Stop() {
	a.stopOnce.Do(func() {
		a.stopped = true
		close(a.stopSignal)
		a.session.End()
		a.session.Close()
		a.encoded = ""
	})
	a.workers.Wait()
	a.providers.Stop()
	a.sources.Stop()
	a.targets.Stop()
	a.comparisonChoices.Stop()
}

// Delete releases models after their QML consumers have been destroyed.
func (a *Adapter) Delete() {
	a.Stop()
	a.targets.Delete()
	a.sources.Delete()
	a.providers.Delete()
	a.comparisonChoices.Delete()
	runtime.SetFinalizer(a.model, nil)
	a.model.Delete()
}
