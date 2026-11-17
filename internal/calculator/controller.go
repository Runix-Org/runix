package calculator

import (
	"context"
	"slices"
	"sync"
)

// QueryStatus describes interactive state; only QueryReady has a copy target.
type QueryStatus string

const (
	QueryInactive QueryStatus = "inactive"
	QueryLoading  QueryStatus = "loading"
	QueryHidden   QueryStatus = "hidden"
	QueryReady    QueryStatus = "ready"
)

// Snapshot is an owned value, independent of native storage and later updates.
// InitialSelection is permission, not a command to override deliberate selection.
type Snapshot struct {
	InputRevision       uint64
	CalculationRevision uint64
	CurrencyRevision    uint64
	Input               string
	Status              QueryStatus
	QueryResult
	InitialSelection bool
}

func (s Snapshot) owned() Snapshot {
	s.Diagnostics = slices.Clone(s.Diagnostics)
	s.CurrencySources = slices.Clone(s.CurrencySources)
	return s
}

type calculation struct {
	inputRevision, revision, currencyRevision uint64
	input                                     string
	initial                                   bool
}

type completion struct {
	request calculation
	result  QueryResult
}

// Controller owns one evaluation worker, one replaceable pending request and one
// coalesced owner-thread delivery. All methods except Stats, and every apply call,
// belong to the same owner thread. post must enqueue asynchronously on that thread.
// Callbacks must not reenter the controller. Close before releasing the runtime or
// owner-thread consumers; already posted callbacks then become inert.
type Controller struct {
	evaluate func(context.Context, string) QueryResult
	post     func(func())
	apply    func(Snapshot)

	mu           sync.Mutex
	cond         *sync.Cond
	pending      *calculation
	activeCancel context.CancelFunc
	mailbox      *completion
	posted       bool
	closed       bool
	done         chan struct{}

	current          Snapshot
	submitted        bool
	enabled          bool
	selectionMoved   bool
	currency         bool
	currencyRevision uint64
}

// NewController does not probe the runtime or evaluate an initial query.
// The evaluator must return owned results and join any native cancellation work
// before returning. Runtime.EvaluateQuery satisfies this contract using ABI tokens.
func NewController(
	evaluate func(context.Context, string) QueryResult,
	post func(func()), apply func(Snapshot),
) *Controller {
	c := &Controller{
		evaluate: evaluate, post: post, apply: apply, enabled: true,
		current: Snapshot{Status: QueryInactive}, done: make(chan struct{}),
	}
	c.cond = sync.NewCond(&c.mu)
	go c.run()
	return c
}

// Submit synchronously invalidates the previous answer before returning. Repeated
// submission of the same input/revision (such as a catalog update) does no work.
func (c *Controller) Submit(inputRevision uint64, input string) {
	if c.closed || (c.submitted && c.current.InputRevision == inputRevision && c.current.Input == input) {
		return
	}
	c.selectionMoved = false
	c.currency = false
	c.submitted = true
	c.current.InputRevision = inputRevision
	c.current.Input = input
	c.restart(true)
}

// SelectionMoved records deliberate navigation for this input, including while
// evaluation is loading. A late completion must not become the initial selection.
func (c *Controller) SelectionMoved(inputRevision uint64) {
	if !c.closed && inputRevision == c.current.InputRevision {
		c.selectionMoved = true
		c.current.InitialSelection = false
	}
}

// SetActive cancels interactive work while hidden or outside main search. Resume
// evaluates the preserved input without stealing an existing selection.
func (c *Controller) SetActive(active bool) {
	if c.closed || c.enabled == active {
		return
	}
	c.enabled = active
	c.restart(false)
}

// Refresh invalidates an answer, for example after an explicit runtime reprobe.
func (c *Controller) Refresh() {
	if !c.closed && c.submitted {
		c.restart(false)
	}
}

// RefreshCurrency accepts committed, monotonically increasing data revisions.
// Noncurrency queries are not reevaluated. If recognition is still running, its
// completion is checked against this revision before it can be published.
func (c *Controller) RefreshCurrency(revision uint64) {
	if c.closed || revision <= c.currencyRevision {
		return
	}
	c.currencyRevision = revision
	if c.currency && c.submitted {
		c.restart(false)
	}
}

// State returns an owned snapshot. Loading/inactive snapshots contain no answer.
func (c *Controller) State() Snapshot { return c.current.owned() }

func (c *Controller) restart(initial bool) {
	c.mu.Lock()
	if c.activeCancel != nil {
		c.activeCancel()
	}
	c.pending = nil
	c.mailbox = nil
	c.current.CalculationRevision++
	c.current.CurrencyRevision = c.currencyRevision
	c.current.QueryResult = QueryResult{Result: Result{
		Input: c.current.Input, PreparedInput: c.current.Input,
	}}
	c.current.InitialSelection = false
	c.current.Status = QueryInactive
	if c.enabled && c.submitted {
		c.current.Status = QueryLoading
		c.pending = &calculation{
			inputRevision: c.current.InputRevision, revision: c.current.CalculationRevision,
			currencyRevision: c.currencyRevision, input: c.current.Input, initial: initial,
		}
		c.cond.Signal()
	}
	c.mu.Unlock()
	c.apply(c.current.owned())
}

func (c *Controller) run() {
	defer close(c.done)
	for {
		c.mu.Lock()
		for c.pending == nil && !c.closed {
			c.cond.Wait()
		}
		if c.closed {
			c.mu.Unlock()
			return
		}
		req := *c.pending
		c.pending = nil
		ctx, cancel := context.WithCancel(context.Background())
		c.activeCancel = cancel
		c.mu.Unlock()

		result := c.evaluate(ctx, req.input)
		cancel() // The evaluator has already joined its token-scoped native watcher.

		c.mu.Lock()
		c.activeCancel = nil
		if !c.closed && req.revision == c.current.CalculationRevision {
			c.mailbox = &completion{request: req, result: result}
			if !c.posted {
				c.posted = true
				c.post(c.deliver)
			}
		}
		c.mu.Unlock()
	}
}

func (c *Controller) deliver() {
	c.mu.Lock()
	update := c.mailbox
	c.mailbox = nil
	c.posted = false
	valid := !c.closed && update != nil && update.request.revision == c.current.CalculationRevision
	c.mu.Unlock()
	if !valid {
		return
	}
	c.currency = update.result.Syntax.Currency || update.result.CurrencyUsed
	if c.currency && update.request.currencyRevision != c.currencyRevision {
		c.restart(false)
		return
	}
	c.current.QueryResult = update.result
	c.current.Status = QueryHidden
	if update.result.Reason == IntentEligible {
		c.current.Status = QueryReady
		c.current.InitialSelection = update.request.initial && !c.selectionMoved
	} else {
		c.current.Answer = ""
		c.current.CopyAnswer = ""
	}
	c.apply(c.current.owned())
}

// Close cancels and joins evaluation and native cancellation before returning.
// Owner-thread serialization means delivery cannot be in flight during Close.
// Queued closures retain only this inert controller, not Qt consumers or runtime.
func (c *Controller) Close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		if c.activeCancel != nil {
			c.activeCancel()
		}
		c.pending = nil
		c.mailbox = nil
		c.cond.Broadcast()
	}
	c.posted = false
	c.mu.Unlock()
	<-c.done
	c.current.QueryResult = QueryResult{}
	c.current.Status = QueryInactive
	c.current.InitialSelection = false
	c.evaluate, c.post, c.apply = nil, nil, nil
}

// ControllerStats reports bounded occupancy, not a goroutine-count promise.
type ControllerStats struct{ Active, Pending, Delivery int }

func (c *Controller) Stats() ControllerStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := ControllerStats{}
	if c.activeCancel != nil {
		stats.Active = 1
	}
	if c.pending != nil {
		stats.Pending = 1
	}
	if c.posted {
		stats.Delivery = 1
	}
	return stats
}
