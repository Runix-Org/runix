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
	"runix/internal/confirmation"
	"runix/internal/notifications"
	"runix/internal/translation"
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
	ContextKey            string          `json:"contextKey"`
	Active                bool            `json:"active"`
	Source                string          `json:"source"`
	Preedit               bool            `json:"preedit"`
	Provider              string          `json:"provider"`
	SourceLanguage        string          `json:"sourceLanguage"`
	TargetLanguage        string          `json:"targetLanguage"`
	ReverseTargetLanguage string          `json:"reverseTargetLanguage"`
	AutoReverse           bool            `json:"autoReverse"`
	AutoTranslate         bool            `json:"autoTranslate"`
	State                 string          `json:"state"`
	Result                string          `json:"result"`
	ActualSource          string          `json:"actualSource"`
	ActualTarget          string          `json:"actualTarget"`
	Reversed              bool            `json:"reversed"`
	UnknownSource         bool            `json:"unknownSource"`
	UnchangedWarning      bool            `json:"unchangedWarning"`
	CanCopy               bool            `json:"canCopy"`
	CanCompare            bool            `json:"canCompare"`
	CanSwap               bool            `json:"canSwap"`
	DetectedSource        string          `json:"detectedSource"`
	Status                string          `json:"status"`
	Error                 string          `json:"error"`
	SwapReason            string          `json:"swapReason"`
	Actions               []action        `json:"actions"`
	Comparison            comparisonState `json:"comparison"`
	SelectedRecipients    []string        `json:"selectedRecipients"`
	CodePoints            int             `json:"codePoints"`
	Effect                string          `json:"effect"`
	EffectSequence        string          `json:"effectSequence"`
}

type comparisonState struct {
	Run   uint64             `json:"run"`
	Items []comparisonResult `json:"items"`
}

type comparisonResult struct {
	Provider string `json:"provider"`
	State    string `json:"state"`
	Text     string `json:"text"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Error    string `json:"error"`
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
	confirmations       *confirmation.Service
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
	effectSequence      uint64
}

// Install exposes translationState and the three searchable choice catalogs.
func Install(engine *qml.QQmlApplicationEngine, service *translation.Service,
	confirmations *confirmation.Service, publisher notifications.Publisher,
) (*Adapter, error) {
	if engine == nil || service == nil {
		return nil, fmt.Errorf("translation view requires an engine and service")
	}
	a := &Adapter{
		session: translation.NewSession(service), confirmations: confirmations,
		publisher: publisher, model: qt.NewQAbstractListModel(), stopSignal: make(chan struct{}),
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
		engine, "translateProviderChoices", translation.ProviderChoices(translation.Providers()),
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
						a.publish()
					}
				})
			}
		case <-a.stopSignal:
			return
		}
	}
}

func (a *Adapter) publish() {
	if a.stopped {
		return
	}
	v := a.session.View()
	c := v.Choices
	s := snapshot{
		ContextKey: identityKey(v.Identity), Active: v.Active, Source: v.Source,
		CodePoints: utf8.RuneCountInString(v.Source), Preedit: v.Preedit,
		Provider: c.Provider, SourceLanguage: c.Source, TargetLanguage: c.Target,
		ReverseTargetLanguage: c.ReverseTarget,
		AutoReverse:           c.AutoReverse, AutoTranslate: c.AutoTranslate,
		State: string(v.State), Result: v.Result.Text,
		ActualSource: v.Result.Source, ActualTarget: v.Result.Target, Reversed: v.Result.Reversed,
		UnknownSource: v.Result.UnknownSource, UnchangedWarning: v.Result.UnchangedWarning, CanCopy: v.CanCopy,
		CanSwap: v.CanSwap, DetectedSource: v.Result.Source, SwapReason: v.SwapReason,
		CanCompare:         v.CanCompare,
		Comparison:         comparisonSnapshot(v.Comparison),
		SelectedRecipients: append([]string(nil), a.selectedRecipients...),
		Actions:            a.actions(v), Effect: a.effect, EffectSequence: strconv.FormatUint(a.effectSequence, 10),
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
	primary.Shortcut = "Ctrl+Enter"
	ready := v.Active && !v.Preedit
	return []action{
		primary,
		{ID: "copy-source", Label: "Copy Source", Enabled: ready && v.Source != ""},
		{ID: "paste-source", Label: "Paste Source", Enabled: ready},
		{ID: "change-provider", Label: "Change Provider", Enabled: ready},
		{ID: "change-source", Label: "Change Source Language", Enabled: ready, Shortcut: "Ctrl+Shift+P"},
		{ID: "change-target", Label: "Change Target Language", Enabled: ready, Shortcut: "Ctrl+P"},
		{ID: "swap", Label: "Swap", Enabled: ready && v.CanSwap, Shortcut: "Ctrl+S"},
		{ID: "clear", Label: "Clear Source", Enabled: ready && v.Source != ""},
		{
			ID: "default-provider", Label: "Set Current Provider as Default",
			Enabled: ready && !a.savingDefaults, Busy: a.savingDefaults,
		},
		{
			ID: "default-languages", Label: "Save Languages as Defaults",
			Enabled: ready && !a.savingDefaults, Busy: a.savingDefaults,
		},
		{ID: "open-settings", Label: "Open Translation Settings", Enabled: ready},
		{
			ID: "compare", Label: "Compare Providers",
			Enabled: ready && v.CanCompare && len(a.session.ComparisonChoices(v.Identity)) > 0,
		},
	}
}

func primaryAction(v translation.SessionView) action {
	ready := v.Active && !v.Preedit
	switch v.State {
	case translation.Ready:
		return action{ID: "copy", Label: "Copy Translation", Enabled: ready && v.CanCopy}
	case translation.Loading:
		return action{ID: "primary", Label: "Translating"}
	case translation.ConsentRequired:
		return action{ID: "primary", Label: "Enable cloud translation", Enabled: ready}
	case translation.AwaitingInput, translation.Pending:
		return action{ID: "primary", Label: "Translate Now", Enabled: ready}
	case translation.Failed:
		return action{ID: "primary", Label: "Retry", Enabled: ready}
	default:
		return action{ID: "primary", Label: "Translate Now"}
	}
}

func status(v translation.SessionView) string {
	switch v.State {
	case translation.Idle:
		return ""
	case translation.ConsentRequired:
		return "Cloud translation is off. Confirm before sending text."
	case translation.AwaitingInput:
		return "Ready to translate."
	case translation.Pending:
		return "Translation will start shortly."
	case translation.Loading:
		return "Translating…"
	case translation.Ready:
		return "Translation ready."
	case translation.SameLanguage:
		return "Source and target languages match."
	case translation.Invalid, translation.Failed:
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
		if v.CanCopy {
			a.copy(identity)
		} else if v.State == translation.ConsentRequired {
			a.beginConsent(identity)
		} else {
			_ = a.session.TranslateNow(identity)
		}
	case "copy":
		a.copy(identity)
	case "copy-source":
		text, err := a.session.CopySource(identity)
		if err == nil {
			qt.QGuiApplication_Clipboard().SetText(text)
			if a.publisher != nil {
				a.publisher.Create(notifications.Message{
					Source: "translation", Group: "copy", Severity: notifications.Success,
					Title: "Copied source", Persistence: notifications.Ephemeral,
				})
			}
		}
	case "paste-source", "change-provider", "change-source", "change-target", "open-settings":
		a.effect = c.Action
		a.effectSequence++
	case "default-provider", "default-languages":
		a.saveDefaults(identity, c.Action == "default-provider")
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
		if text, err := a.session.CopyComparison(identity, c.Run, c.Provider); err == nil {
			qt.QGuiApplication_Clipboard().SetText(text)
			if a.publisher != nil {
				a.publisher.Create(copiedTranslationNotice())
			}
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
	if a.confirmations == nil || len(recipients) == 0 || len(recipients) > 2 {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		reply := <-a.session.BeginComparison(identity, append([]string(nil), recipients...))
		if reply.Err != nil || reply.Consent == nil {
			return
		}
		mainthread.Start(func() {
			if a.stopped || a.session.View().Identity != identity {
				return
			}
			request := reply.Consent.Notice.Confirmation("Compare translations")
			ticket, err := a.confirmations.Submit(reply.Consent.Notice.Context(), request)
			if err != nil {
				a.inlineError(err)
				return
			}
			a.workers.Add(1)
			go func() {
				defer a.workers.Done()
				outcome, ok := <-ticket.Result
				if !ok {
					outcome = confirmation.Dismissed
				}
				resolved := a.session.ResolveComparison(reply.Consent, outcome)
				err := <-resolved
				mainthread.Start(func() {
					if !a.stopped && err != nil && !errors.Is(err, translation.ErrStaleIntent) &&
						!errors.Is(err, translation.ErrConsent) {
						a.inlineError(err)
					}
					if !a.stopped {
						a.publish()
					}
				})
			}()
		})
	}()
}

func (a *Adapter) saveDefaults(identity translation.SessionIdentity, provider bool) {
	a.savingDefaults = true
	var reply <-chan error
	if provider {
		reply = a.session.SaveProviderDefault(identity)
	} else {
		reply = a.session.SaveLanguageDefaults(identity)
	}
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
					a.uiError = "Could not save translation defaults. Try again."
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
		if c.AutoReverse && c.ReverseTarget == id {
			c.ReverseTarget = c.Target
		}
		c.Target = id
	}
	a.session.Choose(c)
	a.refreshChoices()
	a.publish()
}

func (a *Adapter) refreshChoices() {
	v := a.session.View()
	var provider translation.Provider
	for _, p := range translation.Providers() {
		if p.ID == v.Choices.Provider {
			provider = p
			break
		}
	}
	a.sources.Replace(translation.LanguageChoices(provider, true, v.Choices.Target))
	a.targets.Replace(translation.LanguageChoices(provider, false, v.Choices.Source))
}

func (a *Adapter) copy(identity translation.SessionIdentity) {
	text, err := a.session.CopyTranslation(identity)
	if err != nil {
		return
	}
	qt.QGuiApplication_Clipboard().SetText(text)
	if a.publisher != nil {
		a.publisher.Create(copiedTranslationNotice())
	}
}

func copiedTranslationNotice() notifications.Message {
	return notifications.Message{
		Source: "translation", Group: "copy", Severity: notifications.Success,
		Title: "Copied translation", Persistence: notifications.Ephemeral,
	}
}

func (a *Adapter) beginConsent(identity translation.SessionIdentity) {
	if a.confirmations == nil {
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		reply := <-a.session.BeginConsent(identity)
		if reply.Err != nil || reply.Consent == nil {
			return
		}
		mainthread.Start(func() {
			if a.stopped || a.session.View().Identity != identity {
				return
			}
			request := reply.Consent.Notice.Confirmation("Translate")
			ticket, err := a.confirmations.Submit(reply.Consent.Notice.Context(), request)
			if err != nil {
				a.inlineError(err)
				return
			}
			a.workers.Add(1)
			go func() {
				defer a.workers.Done()
				outcome, ok := <-ticket.Result
				if !ok {
					outcome = confirmation.Dismissed
				}
				resolved := a.session.ResolveConsent(reply.Consent, outcome)
				err := <-resolved
				mainthread.Start(func() {
					if !a.stopped && err != nil && !errors.Is(err, translation.ErrStaleIntent) &&
						!errors.Is(err, translation.ErrConsent) {
						a.inlineError(err)
					}
					if !a.stopped {
						a.publish()
					}
				})
			}()
		})
	}()
}

func (a *Adapter) inlineError(_ error) {
	a.uiError = "Could not confirm translation. Try again."
	a.publish()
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
