package launchable

import (
	"context"
	"sync"
	"time"

	"runix/internal/querykey"
)

type NavigationIntent uint8

const (
	NavigationChild NavigationIntent = iota
	NavigationRoot
)

type (
	LaunchState struct {
		Phase, ID, Name, Error string
		Busy                   bool
	}
	LaunchOutcome struct {
		State LaunchState
		Hide  bool
	}
	QueryContext struct {
		Key                querykey.Key
		QueryRevision      uint64
		ProjectionRevision uint64
		EventRevision      uint64
		RelevanceClass     uint8
		Repair             bool
		RepairKind         string
		Navigation         NavigationIntent
	}
	Activation struct {
		Target Target
		Query  QueryContext
	}
	launchAttempt struct {
		id, name   string
		target     Target
		query      QueryContext
		revision   uint64
		ctx        context.Context
		cancel     context.CancelFunc
		navigating bool
	}
	LaunchController struct {
		handoff            func(context.Context, Target) (ExecutionResult, error)
		post               func(func())
		success            func(Activation)
		acceptanceRevision func() uint64
		navigate           func(string, NavigationIntent, func() bool, func(bool))
		changed            func(LaunchOutcome)
		catalog            *Catalog
		state              LaunchState
		selected           string
		visible            bool
		revision           uint64
		resetPending       bool
		attempt            *launchAttempt
		stopped            bool
		workers            sync.WaitGroup
	}
)

func NewLaunchController(
	handoff func(context.Context, Target) (ExecutionResult, error), post func(func()), changed func(LaunchOutcome),
) *LaunchController {
	return &LaunchController{handoff: handoff, post: post, changed: changed, state: LaunchState{Phase: "idle"}}
}

// SetSuccessHandler installs the thread-safe accounting callback before submitting work.
// External handoffs count on the worker; internal navigation counts after GUI acknowledgement.
func (c *LaunchController) SetSuccessHandler(success func(Activation)) {
	c.success = success
}

// SetAcceptanceRevision captures ordering before external handoff or internal acknowledgement.
func (c *LaunchController) SetAcceptanceRevision(next func() uint64) {
	c.acceptanceRevision = next
}

// SetNavigationHandler installs GUI-owner navigation before submitting work.
// The validator must be checked immediately before navigation mutates the screen.
func (c *LaunchController) SetNavigationHandler(
	navigate func(string, NavigationIntent, func() bool, func(bool)),
) {
	c.navigate = navigate
}

func (c *LaunchController) emit(hide bool) {
	if c.changed != nil {
		c.changed(LaunchOutcome{State: c.state, Hide: hide})
	}
}

func (c *LaunchController) SetCatalog(v *Catalog) {
	if !c.stopped {
		c.catalog = v
	}
}

func (c *LaunchController) Select(id string) {
	if c.stopped || c.selected == id {
		return
	}
	c.selected = id
	if c.state.Error != "" {
		c.state = LaunchState{Phase: "idle", ID: id}
		c.emit(false)
	}
}

func (c *LaunchController) Submit(id string, generation uint64, query QueryContext) bool {
	if c.stopped || c.attempt != nil {
		return false
	}
	c.selected = id
	if c.catalog == nil {
		c.fail(id, "Results changed; select the item again")
		return false
	}
	_, target, ok := c.catalog.Lookup(id)
	if !ok || target.Generation != generation {
		c.fail(id, "Results changed; select the item again")
		return false
	}
	name := c.catalog.byID[id].Title
	if name == "" {
		name = id
	}
	if c.acceptanceRevision != nil && query.EventRevision == 0 {
		query.EventRevision = c.acceptanceRevision()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	a := &launchAttempt{
		id: id, name: name, target: target, query: query, revision: c.revision, ctx: ctx, cancel: cancel,
	}
	c.attempt = a
	c.state = LaunchState{Phase: "submitting", ID: id, Name: name, Busy: true}
	c.emit(false)
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		result, err := c.handoff(ctx, target)
		if err != nil || result.Navigation == "" {
			cancel()
		}
		if err == nil && result.Navigation == "" && c.success != nil {
			c.success(Activation{Target: a.target, Query: a.query})
		}
		if c.post != nil {
			c.post(func() { c.complete(a, result, err) })
		} else {
			cancel()
		}
	}()
	return true
}

func (c *LaunchController) fail(id, msg string) {
	name := ""
	if c.catalog != nil {
		if r, _, ok := c.catalog.Lookup(id); ok {
			name = r.Title
		}
	}
	c.state = LaunchState{Phase: "failed", ID: id, Name: name, Error: msg}
	c.emit(false)
}

func (c *LaunchController) navigationValid(a *launchAttempt) bool {
	if c.stopped || c.attempt != a || c.revision != a.revision &&
		(a.query.Navigation != NavigationRoot || !a.navigating) ||
		(c.queryRequiresVisible(a) && (!c.visible || c.selected != a.id)) ||
		a.ctx.Err() != nil || c.catalog == nil {
		return false
	}
	_, current, ok := c.catalog.Lookup(a.id)
	return ok && current == a.target
}

func (c *LaunchController) queryRequiresVisible(a *launchAttempt) bool {
	return a.query.Navigation != NavigationRoot
}

func (c *LaunchController) complete(a *launchAttempt, result ExecutionResult, err error) {
	if c.stopped || c.attempt != a {
		return
	}
	if err != nil {
		a.cancel()
		c.attempt = nil
		c.state = LaunchState{Phase: "failed", ID: a.id, Name: a.name, Error: err.Error()}
		c.emit(false)
		return
	}
	if result.Navigation != "" {
		if !c.navigationValid(a) {
			a.cancel()
			c.attempt = nil
			c.state = LaunchState{Phase: "idle"}
			c.emit(false)
			return
		}
		if c.navigate == nil {
			a.cancel()
			c.attempt = nil
			c.fail(a.id, "Could not open the requested form")
			return
		}
		// The handoff deadline governs preparation, not a pending user decision.
		a.cancel()
		a.ctx, a.cancel = context.WithCancel(context.Background())
		// A root navigator owns guarded presentation of its old session for exit decisions.
		// Its adapter captures screen/visibility revisions before any asynchronous decision.
		a.navigating = true
		completed := false
		c.navigate(result.Navigation, a.query.Navigation,
			func() bool { return !completed && c.navigationValid(a) },
			func(opened bool) {
				if completed || c.stopped || c.attempt != a {
					return
				}
				completed = true
				a.cancel()
				c.attempt = nil
				if !opened {
					c.fail(a.id, "Could not open the requested form")
					return
				}
				if c.success != nil {
					c.success(Activation{Target: a.target, Query: a.query})
				}
				c.state = LaunchState{Phase: "succeeded", ID: a.id, Name: a.name}
				c.emit(false)
			})
		return
	}
	a.cancel()
	c.attempt = nil
	c.state = LaunchState{Phase: "succeeded", ID: a.id, Name: a.name}
	c.resetPending = true
	c.emit(c.visible && c.revision == a.revision)
}

func (c *LaunchController) VisibilityChanged(v bool) {
	if c.stopped || c.visible == v {
		return
	}
	c.visible = v
	c.revision++
}

func (c *LaunchController) BeforeShow() bool {
	if c.stopped || !c.resetPending {
		return false
	}
	c.resetPending = false
	return true
}

func (c *LaunchController) Stop() {
	if c.stopped {
		return
	}
	c.stopped = true
	if c.attempt != nil {
		c.attempt.cancel()
		c.attempt = nil
	}
	c.workers.Wait()
}
