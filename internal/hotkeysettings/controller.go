package hotkeysettings

import (
	"context"
	"encoding/json"
	"errors"

	"runix/internal/preferences"
	"runix/internal/waylandhotkey"
)

// UICommand is one serialized settings operation. Zero guards disable stale-view checks.
type UICommand struct {
	Action                 string                    `json:"action"`
	Combination            waylandhotkey.Combination `json:"combination"`
	Target                 Assignment                `json:"target"`
	Hidden                 bool                      `json:"hidden"`
	PreviewToken           uint64                    `json:"preview_token,omitempty"`
	ExpectedRevision       uint64                    `json:"expected_revision,omitempty"`
	ExpectedGeneration     uint64                    `json:"expected_generation,omitempty"`
	ExpectedTargetRevision uint64                    `json:"expected_target_revision,omitempty"`
}

type ActivationContext struct {
	Serial    uint32
	Timestamp uint64
	Phase     string
	Opaque    any `json:"-"`
}
type (
	Ownership       uint8
	OperationResult string
)

const (
	ResultPending     OperationResult = "pending"
	ResultActive      OperationResult = "active"
	ResultRegistered  OperationResult = "registered"
	ResultUnassigned  OperationResult = "unassigned"
	ResultConflict    OperationResult = "conflict"
	ResultDenied      OperationResult = "denied"
	ResultRevoked     OperationResult = "revoked"
	ResultUnsupported OperationResult = "unsupported"
	ResultDisabled    OperationResult = "disabled"
	ResultUnavailable OperationResult = "unavailable"
	ResultError       OperationResult = "error"
	ResultCancelled   OperationResult = "cancelled"
	ResultMismatch    OperationResult = "mismatch"
	ResultUnconfirmed OperationResult = "unconfirmed"
)

type OperationError struct {
	Result      OperationResult
	Code        string
	Message     string
	Interactive bool
}

func (e *OperationError) Error() string { return e.Message }

const (
	ApplicationManaged Ownership = iota + 1
	SystemManaged
)

type Capabilities struct {
	Ownership          Ownership
	Keyboard           bool
	ModifierOnly       bool
	MouseButton        bool
	PressRelease       bool
	AtomicRebind       bool
	StructuredConflict bool
	ExternalConfigure  bool
	InteractiveStartup bool
	RecorderSuspends   bool
}

type Completion struct {
	RequestID    uint64
	Binding      Binding
	Effective    *waylandhotkey.Trigger
	Description  string
	Results      []BindingResult
	Err          error
	Reconfigured bool
	Compensation bool
}

type TargetStatus struct {
	Target        Assignment             `json:"target"`
	Status        string                 `json:"status"`
	Registration  OperationResult        `json:"registration"`
	State         OperationResult        `json:"state"`
	Preferred     *waylandhotkey.Trigger `json:"preferred,omitempty"`
	Effective     *waylandhotkey.Trigger `json:"effective,omitempty"`
	Description   string                 `json:"description,omitempty"`
	Progress      OperationResult        `json:"progress"`
	LastResult    OperationResult        `json:"last_result"`
	ConflictOwner string                 `json:"conflict_owner,omitempty"`
	Error         string                 `json:"error,omitempty"`
	CheckAgain    bool                   `json:"check_again"`
}

type UISnapshot struct {
	SelectedTarget    Assignment                 `json:"selected_target"`
	Saved             *Assignment                `json:"saved"`
	Assignments       []Assignment               `json:"assignments"`
	Targets           []TargetStatus             `json:"targets"`
	Problems          []RecoveryProblem          `json:"problems"`
	StartupComplete   bool                       `json:"startup_complete"`
	Status            string                     `json:"status"`
	Error             string                     `json:"error"`
	ErrorEvent        bool                       `json:"-"`
	Candidate         *waylandhotkey.Combination `json:"candidate"`
	CandidateLabel    string                     `json:"candidate_label"`
	SavedLabel        string                     `json:"saved_label"`
	CandidateStatus   string                     `json:"candidate_status"`
	CandidateError    string                     `json:"candidate_error"`
	CanSave           bool                       `json:"can_save"`
	Onboarding        bool                       `json:"onboarding"`
	Completed         bool                       `json:"completed"`
	Available         bool                       `json:"available"`
	Suspended         bool                       `json:"suspended"`
	CheckAgain        bool                       `json:"check_again"`
	Pending           bool                       `json:"pending"`
	Capabilities      Capabilities               `json:"capabilities"`
	State             OperationResult            `json:"state"`
	LastResult        OperationResult            `json:"last_result"`
	ConflictOwner     string                     `json:"conflict_owner,omitempty"`
	BackendName       string                     `json:"backend_name"`
	XXAvailable       bool                       `json:"xx_available"`
	PortalVersion     uint32                     `json:"portal_version"`
	ConnectionStatus  string                     `json:"connection_status"`
	ActiveCount       int                        `json:"active_count"`
	ErrorCount        int                        `json:"error_count"`
	RecoveryEvents    []RecoveryEvent            `json:"recovery_events"`
	RepairRequired    bool                       `json:"repair_required"`
	SessionStatus     string                     `json:"session_status"`
	Revision          uint64                     `json:"revision"`
	BackendGeneration uint64                     `json:"backend_generation"`
	TargetRevision    uint64                     `json:"target_revision"`
	PreviewToken      uint64                     `json:"preview_token"`
}
type RecoveryProblem struct {
	Target   Assignment      `json:"target"`
	State    OperationResult `json:"state"`
	Reason   string          `json:"reason"`
	CanRetry bool            `json:"can_retry"`
	Skipped  bool            `json:"skipped"`
}

type RecoveryEvent struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Binding interface {
	ID() uint64
	Valid() bool
	Activate()
	Close()
}

type ReconfigurableBinding interface {
	Binding
	Reconfigure(context.Context, Assignment) error
}

type Event struct {
	Kind       string
	BindingID  string
	Binding    Binding
	Phase      string
	Timestamp  uint64
	Context    ActivationContext
	Reason     uint32
	Message    string
	Code       string
	Available  bool
	Generation uint64
	Results    []BindingResult
}

type Backend interface {
	Capabilities() Capabilities
	Events() <-chan Event
}

type ApplicationBackend interface {
	Request(context.Context, Assignment) (Binding, error)
}

type BindingResult struct {
	ID            string
	Status        OperationResult
	Effective     *waylandhotkey.Trigger
	Description   string
	ConflictOwner string
	Error         error
	Generation    uint64
}

type SystemBackend interface {
	Reconcile(context.Context, []Assignment) ([]BindingResult, error)
	Configure(context.Context) error
}

type assignmentTarget struct{ action, provider, item string }

func targetKey(a Assignment) assignmentTarget {
	return assignmentTarget{action: a.Action, provider: a.ProviderID, item: a.ItemID}
}

type targetRuntime struct {
	binding         Binding
	lease           *activationLease
	revoked         bool
	skipped         bool
	retry           bool
	restore         bool
	err             string
	state           OperationResult
	registration    OperationResult
	effective       *waylandhotkey.Trigger
	description     string
	lastResult      OperationResult
	conflictOwner   string
	revision        uint64
	eventGeneration uint64
}

type pendingRequest struct {
	ctx          context.Context
	cancel       context.CancelFunc
	a            Assignment
	action       string
	proposed     []Assignment
	old          Assignment
	found        bool
	revision     uint64
	collection   uint64
	generation   uint64
	system       bool
	baseError    string
	reconfigure  bool
	release      chan struct{}
	rebind       ReconfigurableBinding
	compensation bool
	oldEffective *waylandhotkey.Trigger
	previewToken uint64
}
type provisionalBinding struct {
	a           Assignment
	binding     Binding
	effective   *waylandhotkey.Trigger
	description string
	ctx         context.Context
	cancel      context.CancelFunc
	revision    uint64
	generation  uint64
	collection  uint64
}

// Controller and its state are owned by one serial worker. Only immutable
// snapshots and atomic activation leases cross into GUI callbacks.
type Controller struct {
	backend         Backend
	preferences     preferences.Values
	store           store
	snapshot        UISnapshot
	assignments     []Assignment
	states          map[assignmentTarget]*targetRuntime
	selectedTarget  Assignment
	observedStore   bool
	available       bool
	suspended       bool
	loaded          bool
	startupWaiting  bool
	startupContext  context.Context
	targetState     func(Assignment) OperationResult
	invalid         bool
	storeToken      string
	setupDismissed  bool
	completions     chan Completion
	pending         map[uint64]pendingRequest
	nextRequest     uint64
	revision        uint64
	generation      uint64
	targetRevision  uint64
	dispatch        func(Assignment, ActivationContext, func() bool)
	recoveryAllowed bool
	held            map[string]ActivationContext
	preview         *provisionalBinding
	previewToken    uint64
	retired         map[assignmentTarget]bool
	closed          bool
	done            chan struct{}
	tail            chan struct{}
}

func NewController(backend Backend, values preferences.Values) *Controller {
	tail := make(chan struct{})
	close(tail)
	c := &Controller{
		backend: backend, preferences: values,
		recoveryAllowed: backend != nil && backend.Capabilities().Ownership == ApplicationManaged,
		store:           store{values: values},
		states:          make(map[assignmentTarget]*targetRuntime), selectedTarget: Assignment{Action: "toggle"},
		revision: 1, generation: 1, targetRevision: 1,
		completions: make(chan Completion), pending: make(map[uint64]pendingRequest),
		done: make(chan struct{}), held: make(map[string]ActivationContext),
		retired: make(map[assignmentTarget]bool), tail: tail,
	}
	return c
}

// Snapshot returns the current immutable view from the controller's serial owner.
func (c *Controller) Snapshot() UISnapshot { return c.view() }

// SetBackendDiagnostics records the selected runtime owner without changing saved intent.
func (c *Controller) SetBackendDiagnostics(name, status string, xxAvailable bool, portalVersion uint32) {
	c.snapshot.BackendName = name
	c.snapshot.ConnectionStatus = status
	c.snapshot.XXAvailable = xxAvailable
	c.snapshot.PortalVersion = portalVersion
}

// SetBackend retires the previous generation before changing the sole runtime owner.
func (c *Controller) SetBackend(backend Backend) {
	if c.closed {
		return
	}
	c.discardPreview()
	c.closeBindings()
	c.startupWaiting, c.startupContext = false, nil
	c.generation++
	c.backend = backend
	c.recoveryAllowed = backend != nil && backend.Capabilities().Ownership == ApplicationManaged
	c.available = false
	for _, a := range c.assignments {
		runtime := c.state(a)
		if !runtime.revoked {
			runtime.state = ResultUnavailable
		}
	}
}

func (c *Controller) Completions() <-chan Completion { return c.completions }

func (c *Controller) SetDispatcher(dispatch func(Assignment, ActivationContext, func() bool)) {
	c.dispatch = dispatch
}

// SetTargetResolver supplies catalog readiness without giving the controller catalog ownership.
// Return ResultPending during discovery, ResultUnavailable for missing targets, or "" when eligible.
func (c *Controller) SetTargetResolver(resolve func(Assignment) OperationResult) {
	c.targetState = resolve
}

func (c *Controller) Capabilities() Capabilities {
	if c.backend != nil {
		return c.backend.Capabilities()
	}
	return Capabilities{}
}

func (c *Controller) state(target Assignment) *targetRuntime {
	key := targetKey(target)
	runtime := c.states[key]
	if runtime == nil {
		runtime = &targetRuntime{}
		runtime.state = ResultUnassigned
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
	if c.closed {
		return c.view()
	}
	if command.Action == "discard-preview" {
		if command.PreviewToken == 0 || command.PreviewToken == c.previewToken {
			c.discardPreview()
		}
		return c.view()
	}
	if (command.ExpectedRevision != 0 && command.ExpectedRevision != c.revision) ||
		(command.ExpectedGeneration != 0 && command.ExpectedGeneration != c.generation) ||
		(command.ExpectedTargetRevision != 0 && command.ExpectedTargetRevision != c.targetRevision) {
		c.fail("This shortcut view is out of date. Refresh it and try again.")
		return c.view()
	}
	switch command.Action {
	case "candidate", "apply", "assign", "remove", "check", "retry-all", "skip-session", "select", "refresh",
		"enable", "disable", "configure", "cancel", "preview", "confirm-preview":
		target := command.Target
		if target.Action == "" && target.ProviderID == "" && target.ItemID == "" {
			target.Action = "toggle"
		}
		if err := target.ValidateTarget(); err != nil {
			c.fail(err.Error())
			return c.view()
		}
		if c.isRetired(target) {
			c.fail("This shortcut command was deleted and can no longer be changed.")
			return c.view()
		}
		if !sameTarget(c.selectedTarget, target) {
			previous := c.selectedTarget
			for _, request := range c.pending {
				if request.action == "apply" && sameTarget(request.a, previous) {
					c.cancelPending(&previous, true)
					break
				}
			}
			c.targetRevision++
			c.discardPreview()
			c.selectedTarget = target
			c.snapshot.Candidate, c.snapshot.CandidateLabel = nil, ""
			c.snapshot.CandidateStatus, c.snapshot.CandidateError, c.snapshot.ConflictOwner = "", "", ""
			c.snapshot.CanSave = false
			if !c.invalid {
				c.snapshot.Error, c.snapshot.ErrorEvent = "", false
			}
		}
	}
	switch command.Action {
	case "preview":
		c.previewRequest(ctx, command.Combination, command.PreviewToken)
	case "confirm-preview":
		c.confirmPreview(ctx, command.PreviewToken)
	case "startup":
		c.startup(ctx, command.Hidden)
	case "select":
		if !c.invalid {
			c.snapshot.Error, c.snapshot.ErrorEvent = "", false
		}
	case "refresh":
		c.refresh()
	case "candidate":
		c.record(command.Combination)
	case "apply":
		c.apply(ctx)
	case "assign":
		if c.Capabilities().Ownership != SystemManaged {
			c.fail("Choose a keyboard shortcut before assigning it.")
			break
		}
		desired := c.selectedTarget
		desired.ID, desired.Preferred, desired.Enabled, desired.Activation = desired.BindingID(), nil, true, "press"
		c.propose(ctx, desired)
	case "cancel":
		c.discardPreview()
		c.cancelPending(&c.selectedTarget, true)
		if c.startupWaiting {
			c.startupWaiting, c.startupContext = false, nil
			for _, saved := range c.assignments {
				if saved.Enabled {
					c.gate(saved, ResultCancelled)
				}
			}
		}
	case "skip-session":
		a, found := c.assignmentFor(c.selectedTarget)
		if !found || !a.Enabled {
			c.fail("There is no enabled shortcut to skip.")
			break
		}
		runtime := c.state(a)
		runtime.skipped = true
		c.cancelPending(&a, false)
		c.retire(a, runtime)
		runtime.state, runtime.lastResult = ResultCancelled, ResultCancelled
		runtime.err = "This shortcut was skipped for this session."
		runtime.retry = true
	case "remove":
		c.remove(ctx)
	case "enable", "disable":
		c.setEnabled(ctx, command.Action == "enable")
	case "check":
		c.retry(ctx)
	case "retry-all":
		c.retryAll(ctx)
	case "configure":
		if c.Capabilities().Ownership != SystemManaged || !c.Capabilities().ExternalConfigure {
			c.fail("System shortcut configuration is unavailable.")
		} else {
			c.begin(ctx, c.selectedTarget, "configure", nil, Assignment{}, false)
		}
	case "skip":
		c.snapshot.Onboarding, c.snapshot.Completed = false, true
		if err := dismissShortcutSetup(c.preferences); err != nil {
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
	result.Problems = make([]RecoveryProblem, 0)
	result.Saved, result.SavedLabel, result.CheckAgain = nil, "", false
	result.Status, result.State, result.LastResult = "unassigned", ResultUnassigned, ""
	result.Pending = c.startupWaiting
	for _, a := range c.assignments {
		runtime := c.state(a)
		state, status := runtime.state, "inactive"
		if state == "" {
			state = ResultUnassigned
		}
		if !a.Enabled {
			state = ResultDisabled
		} else if runtime.binding != nil && runtime.binding.Valid() && runtime.state == ResultActive {
			status, state = "active", ResultActive
		} else if runtime.lease != nil && runtime.lease.valid.Load() && state == ResultActive {
			status = "active"
		}
		progress := OperationResult("")
		if a.Enabled && runtime.state == ResultPending {
			progress = ResultPending
		}
		for _, request := range c.pending {
			if request.system || sameTarget(request.a, a) {
				progress = ResultPending
				break
			}
		}
		if progress != "" && state == ResultUnassigned {
			state = ResultPending
		}
		if c.suspended {
			status = "suspended"
		}
		target := TargetStatus{
			Target: a, Status: status, State: state,
			Registration: runtime.registration,
			Preferred:    a.Preferred, Effective: runtime.effective, Description: runtime.description,
			Progress: progress, LastResult: runtime.lastResult, ConflictOwner: runtime.conflictOwner,
			Error: runtime.err, CheckAgain: a.Enabled && runtime.retry && !c.suspended,
		}
		result.Targets = append(result.Targets, target)
		if targetProblem(target, runtime) {
			reason := runtime.err
			if c.assignmentState(a) == ResultUnavailable {
				reason = "This saved item is unavailable. Restore its source or remove this hotkey."
			} else if reason == "" {
				reason = recoveryReason(target.State)
			}
			result.Problems = append(result.Problems, RecoveryProblem{
				Target: a, State: target.State,
				Reason: reason, CanRetry: c.canRetry(a, runtime, progress), Skipped: runtime.skipped,
			})
		}
		if sameTarget(a, c.selectedTarget) {
			saved := a
			result.Saved, result.SavedLabel, result.CheckAgain = &saved, saved.Label(), target.CheckAgain
			result.Status, result.State, result.LastResult = status, state, runtime.lastResult
		}
	}
	result.ActiveCount, result.ErrorCount = 0, 0
	result.RecoveryEvents = append([]RecoveryEvent(nil), c.snapshot.RecoveryEvents...)
	for _, target := range result.Targets {
		if target.Status == "active" {
			result.ActiveCount++
		}
		if target.Error != "" || target.State == ResultError || target.State == ResultUnavailable ||
			target.State == ResultDenied || target.State == ResultRevoked || target.State == ResultMismatch ||
			target.State == ResultUnconfirmed {
			result.ErrorCount++
		}
	}
	if result.ConnectionStatus == "" {
		if c.backend == nil {
			result.ConnectionStatus = "none"
		} else if c.available {
			result.ConnectionStatus = "connected"
		}
	}
	for _, request := range c.pending {
		if request.system || request.action == "startup" || sameTarget(request.a, c.selectedTarget) {
			result.Pending = true
			break
		}
	}
	if c.suspended {
		result.Status = "suspended"
	}
	if c.invalid {
		result.Status = "degraded"
	}
	result.Available, result.Suspended, result.RepairRequired = c.available && !c.closed, c.suspended, c.invalid
	result.StartupComplete = c.loaded && !c.startupWaiting
	for _, request := range c.pending {
		if request.action == "startup" {
			result.StartupComplete = false
			break
		}
	}
	result.Revision, result.BackendGeneration, result.TargetRevision = c.revision, c.generation, c.targetRevision
	result.PreviewToken = c.previewToken
	result.Capabilities = c.Capabilities()
	if result.Candidate != nil {
		candidate := *result.Candidate
		result.Candidate = &candidate
	}
	c.snapshot.Saved, c.snapshot.SavedLabel, c.snapshot.CheckAgain = result.Saved, result.SavedLabel, result.CheckAgain
	return result
}

func (c *Controller) startup(ctx context.Context, hidden bool) {
	if c.loaded {
		c.snapshot.Onboarding = false
		return
	}
	c.loaded = true
	dismissed, err := shortcutSetupDismissed(c.preferences)
	if err == nil {
		c.setupDismissed = dismissed
	}
	c.refresh()
	if c.invalid {
		return
	}
	c.startupContext = ctx
	c.startupWaiting = true
	c.restoreStartup()
	_, toggleAssigned := c.assignmentFor(Assignment{Action: "toggle"})
	c.snapshot.Onboarding = !hidden && !toggleAssigned && !c.setupDismissed
}

func (c *Controller) refresh() {
	assignments, token, err := c.store.readAll()
	changed := c.observedStore && token != c.storeToken
	if changed || err != nil {
		c.discardPreview()
		c.revision++
		c.generation++
		c.cancelPending(nil, false)
		c.closeBindings()
	}
	c.observedStore, c.storeToken = true, token
	if err != nil {
		c.invalid = true
		c.fail("Could not read shortcut assignments. Check DATA storage, then restart runix: " + err.Error())
		return
	}
	c.invalid, c.assignments = false, assignments
	if changed {
		clear(c.states)
		for _, a := range assignments {
			c.state(a).retry = a.Enabled
		}
		c.fail("Shortcut assignments changed outside runix. Check each assignment before using it.")
	}
}

func (c *Controller) unchangedStore() bool {
	if c.invalid {
		c.fail("Repair shortcut assignments in DATA storage before saving.")
		return false
	}
	_, token, err := c.store.readAll()
	if err != nil || token != c.storeToken {
		c.fail("Shortcut assignments changed outside runix or are invalid. Refresh and repair them before saving.")
		return false
	}
	return true
}

func (c *Controller) record(combination waylandhotkey.Combination) {
	c.discardPreview()
	c.snapshot.Candidate = &combination
	c.snapshot.CandidateLabel = combination.Label()
	c.snapshot.ConflictOwner = ""
	c.snapshot.CanSave, c.snapshot.CandidateError, c.snapshot.CandidateStatus = false, "", "recorded"
	if err := combination.Validate(); err != nil {
		c.snapshot.CandidateError, c.snapshot.CandidateStatus = err.Error(), "invalid"
		return
	}
	trigger := waylandhotkey.Trigger{Kind: waylandhotkey.TriggerKeyboard, Keyboard: combination}
	if owner, found := c.triggerOwner(trigger, c.selectedTarget); found {
		c.conflict(c.selectedTarget, owner)
		return
	}
	c.snapshot.CanSave = true
}

func (c *Controller) triggerOwner(trigger waylandhotkey.Trigger, except Assignment) (Assignment, bool) {
	for _, assignment := range c.assignments {
		if assignment.Enabled && !sameTarget(assignment, except) &&
			assignment.Preferred != nil && assignment.Preferred.Equal(trigger) {
			return assignment, true
		}
	}
	return Assignment{}, false
}

func assignmentsEqual(a, b Assignment) bool {
	if a.ID != b.ID || a.Action != b.Action || a.ProviderID != b.ProviderID || a.ItemID != b.ItemID ||
		a.Enabled != b.Enabled || a.Activation != b.Activation ||
		(a.Preferred == nil) != (b.Preferred == nil) {
		return false
	}
	return a.Preferred == nil || *a.Preferred == *b.Preferred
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
	case "notes-search":
		return "Search Notes"
	case "notes-create":
		return "Create Note"
	case "notes-open-last":
		return "Open Last Note"
	}
	return "this command"
}

func (c *Controller) apply(ctx context.Context) {
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	if c.snapshot.Candidate == nil {
		c.fail("Record a shortcut before saving.")
		return
	}
	trigger := waylandhotkey.Trigger{Kind: waylandhotkey.TriggerKeyboard, Keyboard: *c.snapshot.Candidate}
	desired := c.selectedTarget
	desired.ID, desired.Preferred, desired.Enabled, desired.Activation = desired.BindingID(), &trigger, true, "press"
	c.propose(ctx, desired)
}

func (c *Controller) propose(ctx context.Context, desired Assignment) {
	if c.backend == nil || c.Capabilities().Ownership == 0 {
		c.fail("Global shortcuts are unavailable. Saved assignments were not changed.")
		return
	}
	if !c.unchangedStore() {
		return
	}
	if err := desired.Validate(); err != nil {
		c.fail(err.Error())
		return
	}
	if owner, conflict := c.ownerFor(desired); conflict {
		c.conflict(desired, owner)
		return
	}
	proposed := c.withAssignment(desired)
	if err := validateAssignments(proposed); err != nil {
		c.fail(err.Error())
		return
	}
	old, found := c.assignmentFor(desired)
	runtime := c.state(desired)
	if found && assignmentsEqual(old, desired) {
		active := runtime.binding != nil && runtime.binding.Valid() && !c.suspended
		if active {
			runtime.binding.Activate()
			c.snapshot.CandidateStatus = "active"
		}
		c.snapshot.Completed = true
		c.snapshot.Onboarding, c.snapshot.CanSave = false, false
		return
	}
	runtime.revision++
	c.begin(ctx, desired, "apply", proposed, old, found)
}

func (c *Controller) ownerFor(desired Assignment) (Assignment, bool) {
	if !desired.Enabled || desired.Preferred == nil {
		return Assignment{}, false
	}
	return c.triggerOwner(*desired.Preferred, desired)
}

func (c *Controller) conflict(target, owner Assignment) {
	message := "This shortcut is assigned to " + targetName(owner) + "."
	c.snapshot.CandidateError, c.snapshot.CandidateStatus, c.snapshot.CanSave = message, "invalid", false
	c.snapshot.ConflictOwner = owner.ID
	runtime := c.state(target)
	runtime.conflictOwner, runtime.lastResult = owner.ID, ResultConflict
	c.fail(message)
}

func (c *Controller) withAssignment(desired Assignment) []Assignment {
	proposed := make([]Assignment, 0, len(c.assignments)+1)
	found := false
	for _, a := range c.assignments {
		if sameTarget(a, desired) {
			proposed = append(proposed, desired)
			found = true
		} else {
			proposed = append(proposed, a)
		}
	}
	if !found {
		proposed = append(proposed, desired)
	}
	return proposed
}

func (c *Controller) save(proposed []Assignment) (bool, error) {
	if !c.unchangedStore() {
		return false, errors.New(c.snapshot.Error)
	}
	committed, err := c.store.saveAll(proposed, c.storeToken)
	if !committed {
		var uncertain *uncertainSaveError
		if errors.As(err, &uncertain) {
			c.invalid = true
			c.closeBindings()
		}
		if err == nil {
			err = errors.New("the assignment was not saved")
		}
		return false, err
	}
	c.assignments, c.observedStore = proposed, true
	c.revision++
	saved, token, readErr := c.store.readAll()
	same := len(saved) == len(proposed)
	if same {
		for i := range saved {
			if !assignmentsEqual(saved[i], proposed[i]) {
				same = false
				break
			}
		}
	}
	if readErr != nil || !same {
		c.invalid = true
		c.closeBindings()
		if readErr == nil {
			readErr = errors.New("saved shortcut assignments changed outside runix")
		}
		return true, errors.Join(err, readErr)
	}
	c.storeToken = token
	return true, err
}

func (c *Controller) retry(ctx context.Context) {
	for _, request := range c.pending {
		if request.system || sameTarget(request.a, c.selectedTarget) {
			c.fail("A shortcut check is already in progress.")
			return
		}
	}
	a, found := c.assignmentFor(c.selectedTarget)
	runtime := c.state(c.selectedTarget)
	if !found || !c.retryEligible(a, runtime) || c.suspended {
		c.fail("There is no eligible shortcut re-registration to retry.")
		return
	}
	if !c.unchangedStore() {
		return
	}
	runtime.revoked, runtime.retry, runtime.skipped = false, false, false
	runtime.revision++
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	c.bindSaved(ctx, a)
}

func (c *Controller) retryAll(ctx context.Context) {
	for _, request := range c.pending {
		if request.system {
			c.fail("A system shortcut check is already in progress.")
			return
		}
	}
	if c.suspended || !c.unchangedStore() {
		return
	}
	eligible := false
	for _, a := range c.assignments {
		if c.retryEligible(a, c.state(a)) && !c.pendingFor(a) {
			eligible = true
			break
		}
	}
	if !eligible {
		c.fail("There are no failed shortcuts to retry.")
		return
	}
	if c.Capabilities().Ownership == SystemManaged {
		for _, a := range c.assignments {
			runtime := c.state(a)
			if c.retryEligible(a, runtime) {
				runtime.revoked, runtime.retry, runtime.skipped = false, false, false
				runtime.revision++
			}
		}
		c.reconcile(ctx, "retry-all")
		return
	}
	for _, a := range c.assignments {
		runtime := c.state(a)
		if !c.retryEligible(a, runtime) || c.pendingFor(a) {
			continue
		}
		runtime.revoked, runtime.retry, runtime.skipped = false, false, false
		runtime.revision++
		c.bindSaved(ctx, a)
	}
}

func (c *Controller) pendingFor(a Assignment) bool {
	for _, request := range c.pending {
		if request.system || sameTarget(request.a, a) {
			return true
		}
	}
	return false
}

func (c *Controller) retryEligible(a Assignment, runtime *targetRuntime) bool {
	return a.Enabled && (runtime.retry || runtime.skipped) && !c.suspended && c.backend != nil &&
		c.Capabilities().Ownership != 0 && c.snapshot.ConnectionStatus != "unavailable" &&
		c.assignmentState(a) == ""
}

func (c *Controller) canRetry(a Assignment, runtime *targetRuntime, progress OperationResult) bool {
	return progress != ResultPending && !c.pendingFor(a) && c.retryEligible(a, runtime)
}

func targetProblem(target TargetStatus, runtime *targetRuntime) bool {
	if target.Progress == ResultPending || !target.Target.Enabled {
		return false
	}
	if runtime.err != "" {
		return true
	}
	if runtime.binding != nil && runtime.binding.Valid() || runtime.lease != nil && runtime.lease.valid.Load() {
		return false
	}
	if runtime.skipped {
		return true
	}
	return runtime.retry || target.State == ResultError || target.State == ResultUnavailable ||
		target.State == ResultDenied || target.State == ResultRevoked || target.State == ResultMismatch ||
		target.State == ResultUnconfirmed || target.State == ResultConflict
}

func recoveryReason(state OperationResult) string {
	switch state {
	case ResultUnavailable:
		return "Global shortcuts are unavailable in this session."
	case ResultDenied:
		return "The shortcut request was denied."
	case ResultRevoked:
		return "The shortcut registration was revoked."
	case ResultMismatch:
		return "The backend registered a different shortcut."
	case ResultUnconfirmed:
		return "The backend did not confirm the requested shortcut."
	case ResultConflict:
		return "This shortcut conflicts with another assignment."
	default:
		return "The saved shortcut could not be registered."
	}
}

func (c *Controller) setEnabled(ctx context.Context, enabled bool) {
	c.discardPreview()
	a, found := c.assignmentFor(c.selectedTarget)
	if !found {
		c.fail("There is no saved assignment to change.")
		return
	}
	if a.Enabled == enabled {
		c.snapshot.Completed = true
		return
	}
	if enabled && (c.backend == nil || c.Capabilities().Ownership == 0) {
		c.fail("Global shortcuts are unavailable. The assignment remains disabled.")
		return
	}
	a.Enabled = enabled
	if owner, conflict := c.ownerFor(a); conflict {
		c.conflict(a, owner)
		return
	}
	committed, err := c.save(c.withAssignment(a))
	if !committed {
		c.fail("Could not save shortcut: " + err.Error())
		return
	}
	runtime := c.state(a)
	runtime.revision++
	c.cancelPending(&a, false)
	if !enabled {
		c.retire(a, runtime)
		runtime.state = ResultDisabled
	}
	c.snapshot.Completed = true
	if err != nil {
		c.fail("Shortcut was saved, but durability could not be confirmed: " + err.Error())
	}
	if enabled {
		if c.Capabilities().Ownership == SystemManaged {
			c.reconcile(ctx, "reconcile")
		} else {
			c.bindSaved(ctx, a)
		}
	}
}

func (c *Controller) remove(ctx context.Context) {
	c.discardPreview()
	c.snapshot.Error, c.snapshot.ErrorEvent = "", false
	if !c.unchangedStore() {
		return
	}
	if c.selectedTarget.Action == "toggle" {
		if err := dismissShortcutSetup(c.preferences); err != nil {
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
	committed, writeErr := c.save(proposed)
	if !committed {
		if writeErr == nil {
			writeErr = errors.New("assignment was not committed")
		}
		c.fail("Could not save shortcut removal: " + writeErr.Error())
		return
	}
	runtime := c.state(c.selectedTarget)
	runtime.revision++
	c.cancelPending(&c.selectedTarget, false)
	c.retire(c.selectedTarget, runtime)
	delete(c.states, targetKey(c.selectedTarget))
	c.snapshot.Completed, c.snapshot.Onboarding = true, false
	if writeErr != nil {
		c.fail("Shortcut removal was saved, but durability could not be confirmed: " + writeErr.Error())
	}
}

func (c *Controller) suspend() {
	c.discardPreview()
	if c.suspended {
		return
	}
	c.suspended = true
	if !c.Capabilities().RecorderSuspends {
		for _, a := range c.assignments {
			c.terminate(a, c.state(a))
		}
		return
	}
	c.cancelPending(nil, false)
	for _, a := range c.assignments {
		runtime := c.state(a)
		runtime.restore = runtime.binding != nil && runtime.binding.Valid()
		c.retire(a, runtime)
	}
}

func (c *Controller) resume(ctx context.Context) {
	c.discardPreview()
	if !c.suspended {
		return
	}
	c.suspended = false
	c.restoreStartup()
	if !c.Capabilities().RecorderSuspends {
		for _, a := range c.assignments {
			runtime := c.state(a)
			if a.Enabled && !runtime.revoked &&
				(runtime.state == ResultActive || runtime.state == ResultRegistered) {
				runtime.lease = newActivationLease()
			}
		}
		return
	}
	for _, a := range c.assignments {
		runtime := c.state(a)
		if !runtime.restore || runtime.revoked || runtime.retry {
			continue
		}
		runtime.restore = false
		if runtime.binding != nil && runtime.binding.Valid() {
			runtime.lease = newActivationLease()
			runtime.binding.Activate()
		} else {
			c.begin(ctx, a, "restore", nil, Assignment{}, false)
		}
	}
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

func shortcutSetupDismissed(values preferences.Values) (bool, error) {
	settings, err := values.Read()
	if err != nil {
		return false, err
	}
	var dismissed bool
	raw, ok := settings["shortcut_onboarding_dismissed"]
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(raw, &dismissed); err != nil {
		return false, err
	}
	return dismissed, nil
}

func dismissShortcutSetup(values preferences.Values) error {
	return values.Update(func(settings map[string]json.RawMessage) error {
		settings["shortcut_onboarding_dismissed"] = json.RawMessage("true")
		return nil
	})
}
