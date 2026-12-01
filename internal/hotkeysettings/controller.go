package hotkeysettings

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"runix/internal/preferences"
	"runix/internal/waylandhotkey"
)

// UICommand is one serialized settings operation. A zero Target means launcher toggle.
type UICommand struct {
	Action      string                    `json:"action"`
	Combination waylandhotkey.Combination `json:"combination"`
	Target      Assignment                `json:"target"`
	Hidden      bool                      `json:"hidden"`
}

type TargetStatus struct {
	Target     Assignment `json:"target"`
	Status     string     `json:"status"`
	Error      string     `json:"error,omitempty"`
	CheckAgain bool       `json:"check_again"`
}

type UISnapshot struct {
	SelectedTarget  Assignment                 `json:"selected_target"`
	Saved           *Assignment                `json:"saved"`
	Assignments     []Assignment               `json:"assignments"`
	Targets         []TargetStatus             `json:"targets"`
	Status          string                     `json:"status"`
	Error           string                     `json:"error"`
	ErrorEvent      bool                       `json:"-"`
	Candidate       *waylandhotkey.Combination `json:"candidate"`
	CandidateLabel  string                     `json:"candidate_label"`
	SavedLabel      string                     `json:"saved_label"`
	CandidateStatus string                     `json:"candidate_status"`
	CandidateError  string                     `json:"candidate_error"`
	CanSave         bool                       `json:"can_save"`
	Onboarding      bool                       `json:"onboarding"`
	Completed       bool                       `json:"completed"`
	Available       bool                       `json:"available"`
	Suspended       bool                       `json:"suspended"`
	CheckAgain      bool                       `json:"check_again"`
}

type (
	Binding interface {
		ID() uint64
		Valid() bool
		Activate()
		Close()
	}
	Event struct {
		Kind      string
		Binding   Binding
		Reason    uint32
		Message   string
		Available bool
	}
	Backend interface {
		Request(context.Context, Assignment) (Binding, error)
		Events() <-chan Event
	}
)

type assignmentTarget struct{ action, provider, item string }

func targetKey(a Assignment) assignmentTarget {
	return assignmentTarget{action: a.Action, provider: a.ProviderID, item: a.ItemID}
}

type targetRuntime struct {
	binding Binding
	revoked bool
	retry   bool
	restore bool
	err     string
}

// Controller is owned by the product's serial worker; all targets share one commit path.
type Controller struct {
	backend        Backend
	store          store
	snapshot       UISnapshot
	assignments    []Assignment
	states         map[assignmentTarget]*targetRuntime
	selectedTarget Assignment
	observedFile   bool
	available      bool
	suspended      bool
	loaded         bool
	invalid        bool
	fileToken      string
	setupDismissed bool
}

func NewController(backend Backend) *Controller {
	path, err := configPath()
	c := &Controller{
		backend: backend, store: store{path: path, write: durableWrite},
		states: make(map[assignmentTarget]*targetRuntime), selectedTarget: Assignment{Action: "toggle"},
	}
	if err != nil {
		c.invalid = true
		c.fail(err.Error())
	}
	return c
}

func (c *Controller) state(target Assignment) *targetRuntime {
	key := targetKey(target)
	runtime := c.states[key]
	if runtime == nil {
		runtime = &targetRuntime{}
		c.states[key] = runtime
	}
	return runtime
}

func (c *Controller) assignmentFor(target Assignment) (Assignment, bool) {
	for _, a := range c.assignments {
		if sameTarget(a, target) {
			return a, true
		}
	}
	return Assignment{}, false
}

func (c *Controller) Run(ctx context.Context, command UICommand) UISnapshot {
	c.snapshot.Completed = false
	switch command.Action {
	case "candidate", "apply", "remove", "check", "select", "refresh":
		target := command.Target
		if target.Action == "" && target.ProviderID == "" && target.ItemID == "" {
			target.Action = "toggle"
		}
		if err := target.ValidateTarget(); err != nil {
			c.fail(err.Error())
			return c.view()
		}
		if !sameTarget(c.selectedTarget, target) {
			c.selectedTarget = target
			c.snapshot.Candidate = nil
			c.snapshot.CandidateLabel = ""
			c.snapshot.CandidateStatus = ""
			c.snapshot.CandidateError = ""
			c.snapshot.CanSave = false
			c.snapshot.Completed = false
			if !c.invalid {
				c.snapshot.Error, c.snapshot.ErrorEvent = "", false
			}
		}
	}
	switch command.Action {
	case "startup":
		c.startup(ctx, command.Hidden)
	case "refresh":
		c.refresh()
	case "candidate":
		c.record(command.Combination)
	case "apply":
		c.apply(ctx)
	case "remove":
		c.remove()
	case "check":
		a, found := c.assignmentFor(c.selectedTarget)
		runtime := c.state(c.selectedTarget)
		if !found || !runtime.retry || c.suspended {
			c.fail("There is no shortcut re-registration to retry.")
			break
		}
		c.snapshot.Error, c.snapshot.ErrorEvent = "", false
		runtime.revoked = false
		c.bindSaved(ctx, a)
	case "skip":
		c.snapshot.Onboarding, c.snapshot.Completed = false, true
		if err := dismissShortcutSetup(); err != nil {
			c.fail("Setup skipped, but the choice was not saved: " + err.Error())
		}
	case "suspend":
		c.suspend()
	case "resume":
		c.resume(ctx)
	}
	return c.view()
}

// view allocates only the immutable snapshot handed to the asynchronous GUI consumer.
func (c *Controller) view() UISnapshot {
	result := c.snapshot
	result.SelectedTarget = c.selectedTarget
	result.Assignments = append([]Assignment(nil), c.assignments...)
	result.Targets = make([]TargetStatus, 0, len(c.assignments))
	for _, a := range c.assignments {
		runtime := c.state(a)
		status := "inactive"
		if c.suspended {
			status = "suspended"
		} else if runtime.binding != nil && runtime.binding.Valid() {
			status = "active"
		}
		result.Targets = append(result.Targets, TargetStatus{
			Target: a, Status: status, Error: runtime.err, CheckAgain: runtime.retry && !c.suspended,
		})
	}
	result.Saved, result.SavedLabel, result.CheckAgain = nil, "", false
	result.Status = "unassigned"
	if saved, found := c.assignmentFor(c.selectedTarget); found {
		result.Saved, result.SavedLabel = &saved, saved.Label()
		runtime := c.state(saved)
		result.Status = "inactive"
		result.CheckAgain = runtime.retry && !c.suspended
		if runtime.binding != nil && runtime.binding.Valid() {
			result.Status = "active"
		}
	}
	if c.suspended {
		result.Status = "suspended"
	}
	if c.invalid {
		result.Status = "degraded"
	}
	result.Available, result.Suspended = c.available, c.suspended
	if result.Candidate != nil {
		candidate := *result.Candidate
		result.Candidate = &candidate
	}
	// Keep the selected projection available to serial controller consumers as well.
	c.snapshot.Saved, c.snapshot.SavedLabel = result.Saved, result.SavedLabel
	c.snapshot.Status, c.snapshot.CheckAgain = result.Status, result.CheckAgain
	c.snapshot.Available, c.snapshot.Suspended = result.Available, result.Suspended
	return result
}

func (c *Controller) startup(ctx context.Context, hidden bool) {
	if c.loaded {
		c.snapshot.Onboarding = false
		return
	}
	c.loaded = true
	dismissed, err := shortcutSetupDismissed()
	if err == nil {
		c.setupDismissed = dismissed
	}
	c.refresh()
	if c.invalid {
		return
	}
	for _, a := range c.assignments {
		c.bindSaved(ctx, a)
	}
	_, toggleAssigned := c.assignmentFor(Assignment{Action: "toggle"})
	c.snapshot.Onboarding = !hidden && !toggleAssigned && !c.setupDismissed
}

func (c *Controller) closeBindings() {
	for _, runtime := range c.states {
		if runtime.binding != nil {
			runtime.binding.Close()
			runtime.binding = nil
		}
	}
}

func (c *Controller) refresh() {
	if c.store.path == "" {
		return
	}
	assignments, token, err := c.store.readAll()
	changed := c.observedFile && token != c.fileToken
	if changed || err != nil {
		c.closeBindings()
	}
	c.observedFile, c.fileToken, c.invalid = true, token, err != nil
	if err != nil {
		c.fail(err.Error())
		return
	}
	c.assignments = assignments
	if changed {
		clear(c.states)
		for _, a := range assignments {
			c.state(a).retry = c.available
		}
		c.fail("The shortcut assignment file changed outside runix.")
	}
}

func (c *Controller) unchangedFile() bool {
	_, token, err := c.store.readAll()
	if err != nil || token != c.fileToken {
		c.fail("The shortcut file changed externally or is invalid; refresh and repair it before saving.")
		return false
	}
	return true
}

func (c *Controller) request(ctx context.Context, a Assignment) (Binding, error) {
	if c.backend == nil {
		return nil, errors.New("the native Wayland shortcut backend is unavailable")
	}
	req, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	binding, err := c.backend.Request(req, a)
	if err == nil {
		err = req.Err()
	}
	if err == nil && (binding == nil || !binding.Valid()) {
		err = errors.New("the native backend returned no active binding")
	}
	if err != nil && binding != nil {
		binding.Close()
		binding = nil
	}
	return binding, err
}

func (c *Controller) bindSaved(ctx context.Context, a Assignment) {
	runtime := c.state(a)
	if runtime.revoked || c.suspended {
		return
	}
	if runtime.binding != nil && runtime.binding.Valid() {
		runtime.binding.Activate()
		runtime.restore = false
		return
	}
	if runtime.binding != nil {
		runtime.binding.Close()
		runtime.binding = nil
	}
	binding, err := c.request(ctx, a)
	if err != nil {
		runtime.err, runtime.retry = err.Error(), true
		c.fail(err.Error())
		return
	}
	if !c.unchangedFile() {
		binding.Close()
		runtime.err, runtime.retry = c.snapshot.Error, true
		return
	}
	runtime.binding, runtime.err, runtime.retry, runtime.restore = binding, "", false, false
	c.available = true
	binding.Activate()
}

func (c *Controller) record(combination waylandhotkey.Combination) {
	c.snapshot.Candidate = &combination
	c.snapshot.CandidateLabel = combination.Label()
	c.snapshot.CanSave, c.snapshot.CandidateError, c.snapshot.CandidateStatus = false, "", "recorded"
	if err := combination.Validate(); err != nil {
		c.snapshot.CandidateError, c.snapshot.CandidateStatus = err.Error(), "invalid"
		return
	}
	if owner, found := c.combinationOwner(combination, c.selectedTarget); found {
		message := "This shortcut is assigned to " + targetName(owner) + "."
		c.snapshot.CandidateError, c.snapshot.CandidateStatus = message, "invalid"
		c.snapshot.CanSave = false
		return
	}
	c.snapshot.CanSave = true
}

func (c *Controller) combinationOwner(combination waylandhotkey.Combination, except Assignment) (Assignment, bool) {
	for _, assignment := range c.assignments {
		if !sameTarget(assignment, except) && assignment.Combination == combination {
			return assignment, true
		}
	}
	return Assignment{}, false
}

func targetName(target Assignment) string {
	if target.Action == "toggle" {
		return "Show or hide runix"
	}
	switch target.ItemID {
	case "settings":
		return "Settings"
	case "create-shortcut":
		return "Create shortcut"
	case "notifications-history":
		return "Notifications History"
	case "translate":
		return "Translate"
	}
	return "this command"
}

func (c *Controller) apply(ctx context.Context) {
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	if c.snapshot.Candidate == nil {
		c.fail("Record a shortcut before saving.")
		return
	}
	desired := c.selectedTarget
	desired.Combination = *c.snapshot.Candidate
	if err := desired.Validate(); err != nil {
		c.fail(err.Error())
		return
	}
	if owner, found := c.combinationOwner(desired.Combination, desired); found {
		message := "This shortcut is assigned to " + targetName(owner) + "."
		c.snapshot.CandidateError, c.snapshot.CandidateStatus = message, "invalid"
		c.snapshot.CanSave = false
		c.fail(message)
		return
	}
	if !c.unchangedFile() {
		return
	}
	proposed := make([]Assignment, 0, len(c.assignments)+1)
	old, found := c.assignmentFor(desired)
	for _, a := range c.assignments {
		if sameTarget(a, desired) {
			proposed = append(proposed, desired)
		} else {
			proposed = append(proposed, a)
		}
	}
	if !found {
		proposed = append(proposed, desired)
	}
	if err := validateAssignments(proposed); err != nil {
		c.fail(err.Error())
		return
	}
	runtime := c.state(desired)
	if found && old == desired && runtime.binding != nil && runtime.binding.Valid() {
		if !c.suspended {
			runtime.binding.Activate()
		}
		c.snapshot.Completed, c.snapshot.CandidateStatus = true, "active"
		c.snapshot.Onboarding, c.snapshot.CanSave = false, false
		return
	}
	binding, err := c.request(ctx, desired)
	if err != nil {
		c.snapshot.CandidateStatus, c.snapshot.CandidateError = "denied", err.Error()
		c.fail(err.Error())
		return
	}
	if !c.unchangedFile() || ctx.Err() != nil || !binding.Valid() {
		binding.Close()
		if c.snapshot.Error == "" {
			c.fail("The shortcut request became stale before saving.")
		}
		return
	}
	committed := true
	var writeErr error
	if !found || old != desired {
		committed, writeErr = c.store.saveAll(proposed)
	}
	if !committed {
		binding.Close()
		if writeErr == nil {
			writeErr = errors.New("assignment was not committed")
		}
		c.fail("Could not save shortcut: " + writeErr.Error())
		return
	}
	if runtime.binding != nil {
		runtime.binding.Close()
	}
	c.assignments = proposed
	_, c.fileToken, _ = c.store.readAll()
	c.observedFile = true
	runtime.binding, runtime.err, runtime.revoked, runtime.retry = binding, "", false, false
	runtime.restore = c.suspended
	if binding.Valid() {
		if !c.suspended {
			binding.Activate()
		}
		c.available = true
		c.snapshot.Completed, c.snapshot.CandidateStatus = true, "active"
	} else {
		binding.Close()
		runtime.binding = nil
		runtime.retry = true
		c.snapshot.CandidateStatus = "denied"
		c.fail("The shortcut was saved, but the native binding was revoked before activation.")
	}
	c.snapshot.Onboarding, c.snapshot.CanSave = false, false
	if writeErr != nil {
		c.fail("Shortcut was saved, but durability could not be confirmed: " + writeErr.Error())
	}
}

func (c *Controller) remove() {
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	if !c.unchangedFile() {
		return
	}
	if c.selectedTarget.Action == "toggle" {
		if err := dismissShortcutSetup(); err != nil {
			c.fail("Could not remember shortcut removal; the assignment was not changed: " + err.Error())
			return
		}
	}
	proposed := make([]Assignment, 0, len(c.assignments))
	for _, a := range c.assignments {
		if !sameTarget(a, c.selectedTarget) {
			proposed = append(proposed, a)
		}
	}
	committed, writeErr := c.store.saveAll(proposed)
	if !committed {
		if writeErr == nil {
			writeErr = errors.New("assignment was not committed")
		}
		c.fail("Could not save shortcut removal: " + writeErr.Error())
		return
	}
	runtime := c.state(c.selectedTarget)
	if runtime.binding != nil {
		runtime.binding.Close()
	}
	delete(c.states, targetKey(c.selectedTarget))
	c.assignments = proposed
	_, c.fileToken, _ = c.store.readAll()
	c.observedFile = true
	c.snapshot.Completed, c.snapshot.Onboarding = true, false
	if writeErr != nil {
		c.fail("Shortcut removal was saved, but durability could not be confirmed: " + writeErr.Error())
	}
}

func (c *Controller) suspend() {
	if c.suspended {
		return
	}
	for _, runtime := range c.states {
		runtime.restore = runtime.binding != nil && runtime.binding.Valid()
	}
	c.closeBindings()
	c.suspended = true
}

func (c *Controller) resume(ctx context.Context) {
	if !c.suspended {
		return
	}
	previousError, previousEvent := c.snapshot.Error, c.snapshot.ErrorEvent
	c.suspended = false
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	for _, a := range c.assignments {
		runtime := c.state(a)
		if runtime.restore && !runtime.revoked {
			runtime.restore = false
			c.bindSaved(ctx, a)
		}
	}
	if previousError != "" {
		if c.snapshot.Error != "" && c.snapshot.Error != previousError {
			c.snapshot.Error = previousError + " Could not restore the saved shortcut: " + c.snapshot.Error
		} else {
			c.snapshot.Error = previousError
		}
		c.snapshot.ErrorEvent = previousEvent
	}
}

func (c *Controller) Observe(_ context.Context, event Event) UISnapshot {
	switch event.Kind {
	case "available":
		c.available = event.Available
		if !event.Available {
			c.closeBindings()
			for _, runtime := range c.states {
				runtime.retry, runtime.restore = false, false
			}
			message := event.Message
			if message == "" {
				message = "The compositor does not provide the native Wayland shortcut protocol."
			}
			c.fail(message)
		} else {
			for _, a := range c.assignments {
				runtime := c.state(a)
				if runtime.binding == nil || !runtime.binding.Valid() {
					if runtime.binding != nil {
						runtime.binding.Close()
						runtime.binding = nil
					}
					if !runtime.revoked {
						runtime.retry = true
					}
				}
			}
		}
	case "revoked":
		if event.Binding == nil {
			break
		}
		for _, runtime := range c.states {
			if runtime.binding == nil || runtime.binding.ID() != event.Binding.ID() {
				continue
			}
			runtime.binding.Close()
			runtime.binding = nil
			runtime.revoked, runtime.restore, runtime.retry = true, false, event.Reason == 1
			runtime.err = revocationMessage(event.Reason, event.Message)
			c.fail(runtime.err)
			break
		}
	}
	return c.view()
}

func revocationMessage(reason uint32, advisory string) string {
	message := "The compositor revoked the shortcut for an unknown reason."
	switch reason {
	case 0:
		message = "The compositor removed the shortcut."
	case 1:
		message = "The shortcut was superseded by another binding. Use Check again after resolving the conflict."
	case 2:
		message = "The compositor no longer permits this shortcut."
	}
	if advisory != "" {
		message += " " + advisory
	}
	return message
}

func (c *Controller) fail(message string) {
	c.snapshot.Error, c.snapshot.ErrorEvent = message, message != ""
}

func preferenceRoot() string {
	root := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err == nil {
			root = filepath.Join(home, ".config")
		}
	}
	return root
}

func shortcutSetupDismissed() (bool, error) {
	values, err := preferences.New(preferenceRoot()).Read()
	if err != nil {
		return false, err
	}
	var dismissed bool
	raw, ok := values["shortcut_onboarding_dismissed"]
	if !ok {
		return false, nil
	}
	if err = json.Unmarshal(raw, &dismissed); err != nil {
		return false, err
	}
	return dismissed, nil
}

func dismissShortcutSetup() error {
	return preferences.New(preferenceRoot()).Update(func(values map[string]json.RawMessage) error {
		values["shortcut_onboarding_dismissed"] = json.RawMessage("true")
		return nil
	})
}
