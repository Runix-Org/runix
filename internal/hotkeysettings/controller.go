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

// UICommand is one serialized settings operation. Hidden is used only on initial startup.
type UICommand struct {
	Action      string                    `json:"action"`
	Combination waylandhotkey.Combination `json:"combination"`
	Hidden      bool                      `json:"hidden"`
}

type UISnapshot struct {
	Saved           *Assignment                `json:"saved"`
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
		Request(context.Context, waylandhotkey.Combination) (Binding, error)
		Events() <-chan Event
	}
)

// Controller is owned by the product's serial worker.
type Controller struct {
	backend           Backend
	store             store
	snapshot          UISnapshot
	active            Binding
	activeCombination waylandhotkey.Combination
	observedFile      bool
	available         bool
	suspended         bool
	revoked           bool
	loaded            bool
	fileToken         string
	setupDismissed    bool
}

func NewController(backend Backend) *Controller {
	path, err := configPath()
	if err != nil {
		return &Controller{
			backend:  backend,
			snapshot: UISnapshot{Status: "degraded", Error: err.Error(), ErrorEvent: true},
		}
	}
	return &Controller{
		backend: backend, store: store{path: path, write: durableWrite},
		snapshot: UISnapshot{Status: "unassigned"},
	}
}

func (c *Controller) Run(ctx context.Context, command UICommand) UISnapshot {
	c.snapshot.Completed = false
	switch command.Action {
	case "startup":
		c.startup(ctx, command.Hidden)
	case "refresh":
		c.refresh()
	case "candidate":
		c.record(command.Combination)
	case "check":
		if !c.snapshot.CheckAgain {
			c.fail("There is no shortcut re-registration to retry.")
			break
		}
		c.snapshot.CheckAgain = false
		c.revoked = false
		c.snapshot.Error = ""
		c.snapshot.ErrorEvent = false
		c.bindSaved(ctx)
	case "apply":
		c.apply(ctx)
	case "remove":
		c.remove()
	case "skip":
		c.snapshot.Onboarding = false
		c.snapshot.Completed = true
		if err := dismissShortcutSetup(); err != nil {
			c.fail("Setup skipped, but the choice was not saved: " + err.Error())
		}
	case "suspend":
		c.suspend()
	case "resume":
		c.resume(ctx)
	}
	return c.snapshot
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
	if c.snapshot.Error != "" {
		return
	}
	if c.snapshot.Saved != nil {
		c.bindSaved(ctx)
	}
	c.snapshot.Onboarding = !hidden && c.snapshot.Saved == nil && !c.setupDismissed
}

func (c *Controller) refresh() {
	if c.store.path == "" {
		return
	}
	saved, token, err := c.store.read()
	changed := c.observedFile && token != c.fileToken
	if changed && c.active != nil {
		c.active.Close()
		c.active = nil
		c.revoked = false
	}
	c.observedFile = true
	c.snapshot.Saved = saved
	c.fileToken = token
	c.snapshot.SavedLabel = ""
	if saved != nil {
		c.snapshot.SavedLabel = saved.Label()
	}
	if err != nil {
		c.snapshot.Status = "degraded"
		c.fail(err.Error())
		return
	}
	if changed {
		c.snapshot.Status = "inactive"
		c.fail("The shortcut assignment file changed outside runix.")
		return
	}
	if saved == nil {
		c.snapshot.Status = "unassigned"
	} else if c.active != nil && c.active.Valid() && c.activeCombination == saved.Combination {
		c.snapshot.Status = "active"
	} else {
		c.snapshot.Status = "inactive"
	}
	c.snapshot.Available = c.available
	if c.active != nil && saved == nil {
		c.active.Close()
		c.active = nil
	}
}

func (c *Controller) record(combination waylandhotkey.Combination) {
	c.snapshot.Candidate = &combination
	c.snapshot.CandidateLabel = combination.Label()
	c.snapshot.CanSave = false
	c.snapshot.CandidateError = ""
	c.snapshot.CandidateStatus = "recorded"
	if err := combination.Validate(); err != nil {
		c.snapshot.CandidateError = err.Error()
		c.snapshot.CandidateStatus = "invalid"
		return
	}
	c.snapshot.CanSave = true
}

func (c *Controller) apply(ctx context.Context) {
	c.snapshot.Error = ""
	c.snapshot.ErrorEvent = false
	if c.snapshot.Candidate == nil {
		c.fail("Record a shortcut before saving.")
		return
	}
	combination := *c.snapshot.Candidate
	if err := combination.Validate(); err != nil {
		c.fail(err.Error())
		return
	}
	_, token, readErr := c.store.read()
	if token != c.fileToken || readErr != nil {
		c.fail("The shortcut file changed externally or is invalid; refresh and repair it before saving.")
		return
	}
	if c.snapshot.Saved != nil && c.snapshot.Saved.Combination == combination &&
		c.active != nil && c.active.Valid() && c.activeCombination == combination {
		c.active.Activate()
		c.snapshot.Completed = true
		c.snapshot.Status = "active"
		c.snapshot.CandidateStatus = "active"
		c.snapshot.Onboarding = false
		return
	}
	if c.backend == nil {
		c.fail("The native Wayland shortcut backend is unavailable.")
		return
	}
	requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	binding, err := c.backend.Request(requestCtx, combination)
	if err != nil {
		c.snapshot.CandidateStatus = "denied"
		c.snapshot.CandidateError = err.Error()
		c.fail(err.Error())
		return
	}
	if binding == nil {
		c.fail("The native backend returned no binding.")
		return
	}
	if err = requestCtx.Err(); err != nil {
		binding.Close()
		c.fail(err.Error())
		return
	}
	_, token, readErr = c.store.read()
	if token != c.fileToken || readErr != nil || !binding.Valid() {
		binding.Close()
		c.fail("The shortcut file changed externally or the native request became stale; refresh and try again.")
		return
	}
	if err = requestCtx.Err(); err != nil {
		binding.Close()
		c.fail(err.Error())
		return
	}
	desired := &Assignment{Action: "toggle", Combination: combination}
	committed := true
	var writeErr error
	if c.snapshot.Saved == nil || c.snapshot.Saved.Combination != combination {
		committed, writeErr = c.store.save(desired)
	}
	if !committed {
		binding.Close()
		if writeErr == nil {
			writeErr = errors.New("assignment was not committed")
		}
		c.fail("Could not save shortcut: " + writeErr.Error())
		return
	}
	old := c.active
	c.active = nil
	if old != nil {
		old.Close()
	}
	c.snapshot.Saved = desired
	c.snapshot.SavedLabel = combination.Label()
	_, c.fileToken, _ = c.store.read()
	c.observedFile = true
	if binding.Valid() {
		c.active = binding
		c.activeCombination = combination
		c.available = true
		c.snapshot.Available = true
		binding.Activate()
		c.snapshot.Status = "active"
		c.snapshot.Completed = true
		c.snapshot.CandidateStatus = "active"
	} else {
		binding.Close()
		c.snapshot.Status = "inactive"
		c.snapshot.CandidateStatus = "denied"
		c.fail("The shortcut was saved, but the native binding was revoked before activation.")
	}
	c.snapshot.Onboarding = false
	c.snapshot.CanSave = false
	if writeErr != nil {
		c.fail("Shortcut was saved, but durability could not be confirmed: " + writeErr.Error())
	}
}

func (c *Controller) remove() {
	if c.store.path == "" {
		return
	}
	_, token, err := c.store.read()
	if err != nil {
		c.fail(err.Error())
		return
	}
	if token != c.fileToken {
		c.fail("The shortcut file changed externally; refresh before removing it.")
		return
	}
	if err = dismissShortcutSetup(); err != nil {
		c.fail("Could not remember shortcut removal; the assignment was not changed: " + err.Error())
		return
	}
	committed, writeErr := c.store.save(nil)
	if !committed {
		if writeErr == nil {
			writeErr = errors.New("assignment was not committed")
		}
		c.fail("Could not save shortcut removal: " + writeErr.Error())
		return
	}
	if c.active != nil {
		c.active.Close()
		c.active = nil
	}
	c.snapshot.Saved = nil
	c.snapshot.SavedLabel = ""
	c.snapshot.Status = "unassigned"
	_, c.fileToken, _ = c.store.read()
	c.observedFile = true
	c.snapshot.Completed = true
	c.snapshot.Onboarding = false
	c.snapshot.CheckAgain = false
	if writeErr != nil {
		c.fail("Shortcut removal was saved, but durability could not be confirmed: " + writeErr.Error())
	}
}

func (c *Controller) bindSaved(ctx context.Context) {
	if c.snapshot.Saved == nil || c.backend == nil || c.suspended {
		return
	}
	if c.active != nil && c.active.Valid() && c.activeCombination == c.snapshot.Saved.Combination {
		c.active.Activate()
		c.snapshot.Status = "active"
		return
	}
	if c.active != nil {
		c.active.Close()
		c.active = nil
	}
	req, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	b, err := c.backend.Request(req, c.snapshot.Saved.Combination)
	if err != nil {
		c.snapshot.Status = "inactive"
		c.snapshot.CheckAgain = true
		c.fail(err.Error())
		return
	}
	if b == nil {
		c.snapshot.Status = "inactive"
		c.snapshot.CheckAgain = true
		c.fail("The native backend returned no binding.")
		return
	}
	if req.Err() != nil || ctx.Err() != nil || !b.Valid() {
		b.Close()
		c.snapshot.Status = "inactive"
		return
	}
	c.active = b
	c.activeCombination = c.snapshot.Saved.Combination
	c.available = true
	c.snapshot.Available = true
	c.snapshot.CheckAgain = false
	b.Activate()
	c.snapshot.Status = "active"
	c.snapshot.Error = ""
	c.snapshot.ErrorEvent = false
}

func (c *Controller) suspend() {
	if c.active != nil {
		c.active.Close()
		c.active = nil
	}
	c.suspended = true
	c.snapshot.Suspended = true
	c.snapshot.Status = "suspended"
}

func (c *Controller) resume(ctx context.Context) {
	c.suspended = false
	c.snapshot.Suspended = false
	if !c.revoked && c.snapshot.Saved != nil {
		previousError, previousEvent := c.snapshot.Error, c.snapshot.ErrorEvent
		c.bindSaved(ctx)
		if previousError != "" {
			if c.snapshot.Error != "" && c.snapshot.Error != previousError {
				c.snapshot.Error = previousError + " Could not restore the saved shortcut: " + c.snapshot.Error
			} else {
				c.snapshot.Error = previousError
			}
			c.snapshot.ErrorEvent = previousEvent
		}
	} else if c.snapshot.Saved != nil {
		c.snapshot.Status = "inactive"
	}
}

func (c *Controller) Observe(ctx context.Context, event Event) UISnapshot {
	switch event.Kind {
	case "available":
		c.available = event.Available
		c.snapshot.Available = event.Available
		if !event.Available {
			if c.active != nil {
				c.active.Close()
				c.active = nil
			}
			c.revoked = false
			c.snapshot.Status = "inactive"
			c.snapshot.CheckAgain = false
			message := event.Message
			if message == "" {
				message = "The compositor does not provide the native Wayland shortcut protocol."
			}
			c.fail(message)
		} else {
			if c.snapshot.Saved == nil {
				c.snapshot.Status = "unassigned"
			} else if c.active == nil {
				c.snapshot.CheckAgain = true
			}
		}
	case "revoked":
		if c.active != nil && event.Binding != nil && event.Binding.ID() == c.active.ID() {
			c.active.Close()
			c.active = nil
			c.revoked = true
			c.snapshot.Status = "inactive"
			c.snapshot.CheckAgain = event.Reason == 1
			message := revocationMessage(event.Reason, event.Message)
			c.fail(message)
		}
	}
	return c.snapshot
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
	c.snapshot.Error = message
	c.snapshot.ErrorEvent = message != ""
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
