package calculator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"runix/internal/preferences"
)

const (
	currencyPolicyKey          = "currency_update_interval"
	currencyMetadataKey        = "currency_update_metadata"
	currencyAttemptLimit       = 15 * time.Second
	currencyBodyLimit    int64 = 1_000_000
	currencyStaleAfter         = 48 * time.Hour
)

// CurrencyInterval is an automatic refresh cadence. Only the listed values are valid.
type CurrencyInterval time.Duration

const (
	CurrencyOff     CurrencyInterval = 0
	Currency1Hour   CurrencyInterval = CurrencyInterval(time.Hour)
	Currency2Hours  CurrencyInterval = CurrencyInterval(2 * time.Hour)
	Currency6Hours  CurrencyInterval = CurrencyInterval(6 * time.Hour)
	Currency12Hours CurrencyInterval = CurrencyInterval(12 * time.Hour)
	Currency24Hours CurrencyInterval = CurrencyInterval(24 * time.Hour)
)

func (i CurrencyInterval) valid() bool {
	switch i {
	case CurrencyOff, Currency1Hour, Currency2Hours, Currency6Hours, Currency12Hours, Currency24Hours:
		return true
	default:
		return false
	}
}

// CurrencyOptions injects transfer and time behavior for deterministic embedding.
// Callbacks are synchronous and run outside the service mutex.
type CurrencyOptions struct {
	Client      *http.Client
	Now         func() time.Time
	After       func(time.Duration) <-chan time.Time
	OnCommit    func(uint64)
	OnChange    func()
	OnError     func(error) // Automatic refresh failures only.
	OnOperation func(CurrencyOperation)
	// BeforeRefresh waits for required credentials before the bounded transfer starts.
	// It must observe cancellation and must not open background dialogs.
	BeforeRefresh func(context.Context) error
	sources       func() ([]RateSource, error)
	commit        func(context.Context, []RateDownload) ([]RateCommit, error)
}

// CurrencyOperation describes a manual refresh lifecycle event. Stages are preparing,
// downloading, applying, and finished. CancelOperation validates the active operation ID.
type CurrencyOperation struct {
	ID        uint64
	Stage     string
	Err       error
	Committed bool
	Cancelled bool
	Shutdown  bool
}

const (
	currencyStagePreparing   = "preparing"
	currencyStageDownloading = "downloading"
	currencyStageApplying    = "applying"
	currencyStageFinished    = "finished"
)

type CurrencyFreshness struct {
	Index       int
	QuoteTime   time.Time
	AvailableAt time.Time
	CheckedAt   time.Time
	Fresh       bool
	Stale       bool
	Unknown     bool
	Pending     bool
	Error       string
}

type CurrencyState struct {
	Interval    CurrencyInterval
	Revision    uint64
	Pending     bool
	Closed      bool
	LastError   string
	LastAttempt time.Time
	Sources     []CurrencyFreshness
}

type currencyMetadata struct {
	CheckedAt time.Time `json:"checked_at"`
	QuoteTime time.Time `json:"quote_time"`
}

type currencyMetadataRecord struct {
	Sources     map[string]currencyMetadata `json:"sources"`
	LastAttempt time.Time                   `json:"last_attempt"`
}

type CurrencyService struct {
	runtime       *Runtime
	policyStore   preferences.Values
	metadataStore preferences.Values
	client        *http.Client
	now           func() time.Time
	after         func(time.Duration) <-chan time.Time
	onCommit      func(uint64)
	onChange      func()
	onError       func(error)
	onOperation   func(CurrencyOperation)
	beforeRefresh func(context.Context) error
	sources       func() ([]RateSource, error)
	commit        func(context.Context, []RateDownload) ([]RateCommit, error)
	mu            sync.Mutex
	settingsMu    sync.Mutex
	interval      CurrencyInterval
	metadata      map[int]currencyMetadata
	lastAttempt   time.Time
	sourceErrors  map[int]string
	sourcePending map[int]bool
	revision      uint64
	pending       bool
	finishing     bool
	lastError     string
	closed        bool
	cancel        context.CancelFunc
	activeCancel  context.CancelFunc
	manualID      uint64
	operationID   uint64
	manualCancel  bool
	shutdown      bool
	committed     bool
	wg            sync.WaitGroup
}

// NewCurrencyService loads policy from durable preferences and per-source refresh metadata
// from state preferences. On preference errors it returns an Off service and the error.
func NewCurrencyService(
	runtime *Runtime, policyStore, metadataStore preferences.Values, options CurrencyOptions,
) (*CurrencyService, error) {
	if runtime == nil || policyStore == nil || metadataStore == nil {
		return nil, errors.New("currency service requires runtime and preferences")
	}
	if options.Client == nil {
		options.Client = http.DefaultClient
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.After == nil {
		options.After = time.After
	}
	sources := options.sources
	if sources == nil {
		sources = runtime.CurrencySources
	}
	commit := options.commit
	if commit == nil {
		commit = runtime.CommitCurrency
	}
	s := &CurrencyService{
		runtime: runtime, policyStore: policyStore, metadataStore: metadataStore,
		client: options.Client, now: options.Now, after: options.After,
		onCommit: options.OnCommit, onChange: options.OnChange, onOperation: options.OnOperation,
		beforeRefresh: options.BeforeRefresh,
		sources:       sources, commit: commit,
		onError:  options.OnError,
		metadata: make(map[int]currencyMetadata), sourceErrors: make(map[int]string), sourcePending: make(map[int]bool),
	}
	values, err := policyStore.Read()
	if err != nil {
		return s, err
	}
	if raw, ok := values[currencyPolicyKey]; ok {
		var n int64
		if string(raw) == "null" || json.Unmarshal(raw, &n) != nil {
			return s, errors.New("invalid currency update interval")
		}
		interval := CurrencyInterval(n)
		if !interval.valid() {
			return s, errors.New("invalid currency update interval")
		}
		s.interval = interval
	}
	metadataValues, err := metadataStore.Read()
	if err != nil {
		s.interval = CurrencyOff
		return s, err
	}
	if raw, ok := metadataValues[currencyMetadataKey]; ok {
		var record currencyMetadataRecord
		if string(raw) == "null" || json.Unmarshal(raw, &record) != nil || record.Sources == nil {
			s.interval = CurrencyOff
			return s, errors.New("invalid currency freshness metadata")
		}
		for key, value := range record.Sources {
			if len(key) != 1 || key[0] < '1' || key[0] > '4' {
				s.interval = CurrencyOff
				return s, errors.New("invalid currency source metadata")
			}
			s.metadata[int(key[0]-'0')] = value
		}
		s.lastAttempt = record.LastAttempt
	}
	if s.interval != CurrencyOff {
		s.startScheduler(true)
	}
	return s, nil
}

func (s *CurrencyService) startScheduler(refreshOnStart bool) {
	s.mu.Lock()
	if s.closed || s.interval == CurrencyOff || s.cancel != nil {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.wg.Add(1)
	interval := time.Duration(s.interval)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		if refreshOnStart || s.due(ctx, interval) {
			_ = s.refresh(ctx, false)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.after(interval):
				if s.due(ctx, interval) {
					_ = s.refresh(ctx, false)
				}
			}
		}
	}()
}

func (s *CurrencyService) due(ctx context.Context, interval time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	s.mu.Lock()
	lastAttempt := s.lastAttempt
	s.mu.Unlock()
	now := s.now()
	if !lastAttempt.IsZero() && !lastAttempt.After(now) && now.Sub(lastAttempt) < interval {
		return false
	}
	sources, err := s.sources()
	if err != nil {
		attempt := s.now().UTC()
		s.mu.Lock()
		metadata := cloneCurrencyMetadata(s.metadata)
		s.mu.Unlock()
		if persistErr := s.persistRecord(metadata, attempt); persistErr == nil {
			s.mu.Lock()
			s.lastAttempt = attempt
			s.mu.Unlock()
		}
		_ = s.setError(err)
		return false
	}
	for _, source := range sources {
		s.mu.Lock()
		meta := s.metadata[source.Index]
		s.mu.Unlock()
		basis := meta.CheckedAt
		if basis.IsZero() && source.Timestamp > 0 {
			basis = time.Unix(source.Timestamp, 0)
		}
		if basis.IsZero() || basis.After(now) || now.Sub(basis) >= interval {
			return true
		}
	}
	return false
}

func (s *CurrencyService) SetInterval(interval CurrencyInterval) error {
	if !interval.valid() {
		return errors.New("unsupported currency update interval")
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("currency service is closed")
	}
	old := s.interval
	s.mu.Unlock()
	if old == interval {
		return nil
	}
	if err := s.policyStore.Update(func(values map[string]json.RawMessage) error {
		values[currencyPolicyKey] = json.RawMessage(fmt.Sprintf("%d", interval))
		return nil
	}); err != nil {
		return err
	}
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	if s.activeCancel != nil && s.manualID == 0 {
		s.activeCancel()
	}
	s.interval = interval
	s.lastError = ""
	s.mu.Unlock()
	if interval != CurrencyOff {
		s.startScheduler(false)
	}
	s.notifyChange()
	return nil
}

// Refresh performs an explicit update regardless of the automatic policy.
func (s *CurrencyService) Refresh(ctx context.Context) error { return s.refresh(ctx, true) }

// CancelOperation explicitly cancels the currently active manual refresh once.
func (s *CurrencyService) CancelOperation(id uint64) bool {
	s.mu.Lock()
	if id == 0 || s.closed || !s.pending || s.manualID != id || s.manualCancel || s.activeCancel == nil {
		s.mu.Unlock()
		return false
	}
	s.manualCancel = true
	s.activeCancel()
	s.mu.Unlock()
	return true
}

func (s *CurrencyService) refresh(parent context.Context, manual bool) (retErr error) {
	if err := parent.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		return errors.New("currency service is closed")
	}
	if s.pending || s.finishing {
		s.mu.Unlock()
		cancel()
		return errors.New("currency update is already running")
	}
	s.pending = true
	s.manualID = 0
	s.manualCancel, s.shutdown, s.committed = false, false, false
	if manual {
		s.operationID++
		s.manualID = s.operationID
	}
	s.activeCancel = cancel
	s.wg.Add(1)
	s.lastError = ""
	id := s.manualID
	s.mu.Unlock()
	if manual {
		s.emitOperation(CurrencyOperation{ID: id, Stage: currencyStagePreparing})
	}
	s.notifyChange()
	defer func() {
		cancel()
		s.mu.Lock()
		cancelled, shutdown, committed := s.manualCancel, s.shutdown, s.committed
		if cancelled || shutdown {
			s.lastError = ""
			clear(s.sourceErrors)
		}
		s.pending = false
		s.finishing = true
		s.manualID = 0
		clear(s.sourcePending)
		s.activeCancel = nil
		s.mu.Unlock()
		if manual {
			opErr := retErr
			if cancelled || shutdown {
				opErr = context.Canceled
			}
			s.emitOperation(CurrencyOperation{
				ID: id, Stage: currencyStageFinished, Err: opErr,
				Committed: committed, Cancelled: cancelled, Shutdown: shutdown,
			})
		}
		s.mu.Lock()
		s.finishing = false
		s.mu.Unlock()
		s.notifyChange()
		s.wg.Done()
	}()
	if s.beforeRefresh != nil {
		if err := s.beforeRefresh(ctx); err != nil {
			return s.setError(err)
		}
	}
	ctx, timeoutCancel := context.WithTimeout(ctx, currencyAttemptLimit)
	defer timeoutCancel()
	attempt := s.now().UTC()
	s.mu.Lock()
	metadata := cloneCurrencyMetadata(s.metadata)
	s.mu.Unlock()
	if err := s.persistRecord(metadata, attempt); err != nil {
		return s.setError(err)
	}
	s.mu.Lock()
	s.lastAttempt = attempt
	s.mu.Unlock()
	sources, err := s.sources()
	if err != nil {
		return s.setError(err)
	}
	s.mu.Lock()
	for _, source := range sources {
		s.sourcePending[source.Index] = true
	}
	clear(s.sourceErrors)
	s.mu.Unlock()
	if manual {
		s.emitOperation(CurrencyOperation{ID: id, Stage: currencyStageDownloading})
	}
	s.notifyChange()
	type result struct {
		source   int
		download RateDownload
		err      error
	}
	results := make(chan result, len(sources))
	sem := make(chan struct{}, 4)
	var downloadWG sync.WaitGroup
	for _, source := range sources {
		downloadWG.Add(1)
		go func(source RateSource) {
			defer downloadWG.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results <- result{source: source.Index, err: ctx.Err()}
				return
			}
			defer func() { <-sem }()
			download, downloadErr := s.download(ctx, source)
			results <- result{source: source.Index, download: download, err: downloadErr}
		}(source)
	}
	downloads := make([]RateDownload, 0, len(sources))
	var failures []error
	for range sources {
		item := <-results // Drain every worker before returning, including after cancellation.
		if item.err != nil {
			failures = append(failures, fmt.Errorf("currency source %d: %w", item.source, item.err))
			s.mu.Lock()
			s.sourceErrors[item.source] = item.err.Error()
			s.mu.Unlock()
			s.notifyChange()
		} else {
			downloads = append(downloads, item.download)
		}
	}
	downloadWG.Wait()
	s.mu.Lock()
	apply := len(downloads) > 0 && ctx.Err() == nil
	if apply && manual {
		s.activeCancel = nil
	}
	s.mu.Unlock()
	if apply {
		if manual {
			s.emitOperation(CurrencyOperation{ID: id, Stage: currencyStageApplying})
		}
		commits, commitErr := s.commit(ctx, downloads)
		if commitErr != nil {
			failures = append(failures, commitErr)
		}
		committed := make(map[int]bool, len(commits))
		for _, commit := range commits {
			committed[commit.Index] = true
		}
		for _, download := range downloads {
			if !committed[download.Source.Index] {
				msg := "native currency cache rejected this source"
				s.mu.Lock()
				s.sourceErrors[download.Source.Index] = msg
				s.mu.Unlock()
				failures = append(failures, fmt.Errorf(
					"currency source %d: native currency cache rejected this source", download.Source.Index,
				))
			}
		}
		if len(commits) > 0 {
			checked := s.now().UTC()
			newMeta := make(map[int]currencyMetadata, len(commits))
			for _, commit := range commits {
				newMeta[commit.Index] = currencyMetadata{CheckedAt: checked, QuoteTime: commit.QuoteTime}
			}
			s.mu.Lock()
			merged := cloneCurrencyMetadata(s.metadata)
			for index, meta := range newMeta {
				merged[index] = meta
			}
			s.mu.Unlock()
			persistErr := s.persistRecord(merged, attempt)
			s.mu.Lock()
			if persistErr == nil {
				s.metadata = merged
			} else {
				failures = append(failures, persistErr)
			}
			for index := range newMeta {
				delete(s.sourceErrors, index)
			}
			s.revision++
			revision := s.revision
			s.mu.Unlock()
			s.notifyChange()
			if s.onCommit != nil {
				s.onCommit(revision)
			}
			if manual {
				s.mu.Lock()
				s.committed = true
				s.mu.Unlock()
			}
		}
	}
	if err = ctx.Err(); err != nil {
		failures = append(failures, err)
	}
	if len(failures) > 0 {
		if parent.Err() != nil {
			return parent.Err()
		}
		return s.setError(errors.Join(failures...))
	}
	return nil
}

func cloneCurrencyMetadata(source map[int]currencyMetadata) map[int]currencyMetadata {
	clone := make(map[int]currencyMetadata, len(source))
	for index, metadata := range source {
		clone[index] = metadata
	}
	return clone
}

func (s *CurrencyService) download(ctx context.Context, source RateSource) (RateDownload, error) {
	if !strings.HasPrefix(strings.ToLower(source.URL), "https://") {
		return RateDownload{}, fmt.Errorf("currency source %d is not HTTPS", source.Index)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
	if err != nil {
		return RateDownload{}, err
	}
	client := *s.client
	priorRedirect := client.CheckRedirect
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if !strings.EqualFold(request.URL.Scheme, "https") {
			return errors.New("currency source redirected away from HTTPS")
		}
		if priorRedirect != nil {
			return priorRedirect(request, via)
		}
		if len(via) >= 10 {
			return errors.New("too many currency source redirects")
		}
		return nil
	}
	response, err := client.Do(req)
	if err != nil {
		return RateDownload{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return RateDownload{}, fmt.Errorf("currency source %d returned %s", source.Index, response.Status)
	}
	if response.ContentLength > currencyBodyLimit {
		return RateDownload{}, fmt.Errorf("currency source %d response is too large", source.Index)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, currencyBodyLimit+1))
	if err != nil {
		return RateDownload{}, err
	}
	if int64(len(data)) > currencyBodyLimit {
		return RateDownload{}, fmt.Errorf("currency source %d response is too large", source.Index)
	}
	modified, _ := http.ParseTime(response.Header.Get("Last-Modified"))
	return RateDownload{Source: source, Data: data, Modified: modified}, nil
}

func (s *CurrencyService) persistRecord(metadata map[int]currencyMetadata, lastAttempt time.Time) error {
	encoded := make(map[string]currencyMetadata, len(metadata))
	for index, value := range metadata {
		encoded[fmt.Sprint(index)] = value
	}
	raw, err := json.Marshal(currencyMetadataRecord{Sources: encoded, LastAttempt: lastAttempt})
	if err != nil {
		return err
	}
	return s.metadataStore.Update(func(values map[string]json.RawMessage) error {
		values[currencyMetadataKey] = raw
		return nil
	})
}

func (s *CurrencyService) setError(err error) error {
	s.mu.Lock()
	s.lastError = err.Error()
	closed, manual := s.closed, s.manualID != 0
	s.mu.Unlock()
	s.notifyChange()
	if !manual && !closed && !errors.Is(err, context.Canceled) && s.onError != nil {
		s.onError(err)
	}
	return err
}

func (s *CurrencyService) notifyChange() {
	if s.onChange != nil {
		s.onChange()
	}
}

func (s *CurrencyService) emitOperation(operation CurrencyOperation) {
	if s.onOperation != nil {
		s.onOperation(operation)
	}
}

// State returns an owned service snapshot. No network activity is started by a query.
func (s *CurrencyService) State() CurrencyState {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	state := CurrencyState{
		Interval: s.interval, Revision: s.revision, Pending: s.pending || s.finishing,
		Closed: s.closed, LastError: s.lastError, LastAttempt: s.lastAttempt,
	}
	indices := make(map[int]bool, len(s.metadata)+len(s.sourceErrors)+len(s.sourcePending))
	for index := range s.metadata {
		indices[index] = true
	}
	for index := range s.sourceErrors {
		indices[index] = true
	}
	for index := range s.sourcePending {
		indices[index] = true
	}
	for index := range indices {
		meta := s.metadata[index]
		fresh := currencyFresh(meta, now)
		state.Sources = append(state.Sources, CurrencyFreshness{
			Index: index, QuoteTime: meta.QuoteTime, CheckedAt: meta.CheckedAt,
			Fresh: fresh, Stale: !fresh, Unknown: meta.QuoteTime.IsZero(),
			Pending: s.sourcePending[index], Error: s.sourceErrors[index],
		})
	}
	return state
}

func currencyFresh(meta currencyMetadata, now time.Time) bool {
	return !meta.CheckedAt.IsZero() && !meta.CheckedAt.After(now) &&
		now.Sub(meta.CheckedAt) <= currencyStaleAfter && (meta.QuoteTime.IsZero() || !meta.QuoteTime.After(now))
}

// StateForSources resolves freshness independently for each source consumed by a query.
func (s *CurrencyService) StateForSources(sources []CurrencySource) []CurrencyFreshness {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]CurrencyFreshness, 0, len(sources))
	for _, source := range sources {
		meta := s.metadata[source.Index]
		quote := meta.QuoteTime
		available := time.Time{}
		if source.Timestamp > 0 {
			available = time.Unix(source.Timestamp, 0)
		}
		basis := meta.CheckedAt
		if basis.IsZero() {
			basis = available
		}
		fresh := !basis.IsZero() && !basis.After(now) && now.Sub(basis) <= currencyStaleAfter && !quote.After(now)
		out = append(out, CurrencyFreshness{
			Index: source.Index, QuoteTime: quote, AvailableAt: available, CheckedAt: meta.CheckedAt,
			Fresh: fresh, Stale: !fresh, Unknown: quote.IsZero() || quote.After(now),
			Pending: s.sourcePending[source.Index], Error: s.sourceErrors[source.Index],
		})
	}
	return out
}

// Close cancels and joins automatic or manual refresh work.
func (s *CurrencyService) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.wg.Wait()
		return
	}
	s.closed = true
	if s.manualID != 0 {
		s.shutdown = true
	}
	if s.cancel != nil {
		s.cancel()
	}
	if s.activeCancel != nil {
		if s.manualID != 0 {
			s.shutdown = true
		}
		s.activeCancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
}
