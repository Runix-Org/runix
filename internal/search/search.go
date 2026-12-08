// Package search provides a reusable, deterministic in-memory search index and
// a bounded asynchronous controller for GUI-owned search results.
package search

import (
	"container/heap"
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"runix/internal/frecency"
)

// FieldKind identifies searchable metadata without coupling it to presentation.
type FieldKind string

const (
	FieldName        FieldKind = "name"
	FieldGenericName FieldKind = "generic-name"
	FieldKeyword     FieldKind = "keyword"
	FieldComment     FieldKind = "comment"
	FieldSubtitle    FieldKind = "subtitle"
)

// Field retains one independently searchable metadata value.
type Field struct {
	Kind  FieldKind
	Value string
}

// AliasMatch identifies a strict match against a saved canonical alias.
type AliasMatch uint8

const (
	NoAliasMatch AliasMatch = iota
	PrefixAliasMatch
	ExactAliasMatch
)

// Alias stores the canonical key and its precomputed Unicode rune length.
type Alias struct {
	Key    string
	Length int
}

// AliasLookup finds an alias for an available record.
type AliasLookup func(Record) (Alias, bool)

// TextRange is a half-open span in UTF-16 code units of the original display text.
type TextRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Record is a searchable item. ID is the stable identity supplied by callers.
type Record struct {
	ID, Title, Subtitle, Category string
	Type, PrimaryAction           string
	// DisplayID is a human-readable local identity, separate from the opaque UI key.
	DisplayID string
	// ProviderID distinguishes namespaced identities in merged catalogs.
	ProviderID string
	// CatalogGeneration identifies the immutable source snapshot, independently of query generations.
	CatalogGeneration uint64
	// Fields contains typed metadata. Nil derives only title and meaningful subtitle.
	Fields []Field
	// IconName and IconPath are mutually exclusive trusted presentation data.
	IconName, IconPath string
	// Section labels a presentation group and is empty for ordinary search results.
	Section string
	// Alias is the full committed display text, separate from searchable provider fields.
	Alias string
	// TitleRanges and AliasRanges belong only to the accepted search projection.
	TitleRanges, AliasRanges []TextRange
	// Pinned marks a saved favorite without affecting search ranking.
	Pinned     bool
	AliasMatch AliasMatch
	// RelevanceClass and Repair capture the chosen match provenance for this result.
	RelevanceClass uint8
	Repair         bool
	RepairKind     string
}

// Find performs a query and returns matching records. Implementations may ignore
// cancellation; the controller still prevents obsolete results from applying.
type Find func(context.Context, string) []Record

type indexedField struct {
	kind                 FieldKind
	original, normalized string
	runes                int
	words                []indexedWord
	acronym              string
	priority             int
	policy               FieldPolicy
	titleMap             *titleMap
	sharedFuzzy          bool
}

type indexedWord struct {
	text         string
	runes, start int
}

type queryToken struct {
	text         string
	runes, edits int
	distances    map[string]int
	fuzzy        map[string]tokenQuality
}

type indexedRecord struct {
	record     Record
	fields     []indexedField
	names      []int
	titleLower string
	ordinal    int
}

// Index owns preprocessed values and a policy snapshot for repeated searches.
type Index struct {
	records   []indexedRecord
	policy    Policy
	maxFields int
}

// Personalization is an immutable usage snapshot and the request's captured clock.
type Personalization struct {
	Counts        map[string]int64
	Frecency      map[string]frecency.Value
	NowMS         int64
	QueryStrength func(Record) float64
	// DisableLayout and LayoutAllowed protect both correction branches from special-mode intent.
	DisableLayout bool
	LayoutAllowed func(context.Context, string) bool
}

// Explanation describes the evidence and ordering keys used for one result.
type Explanation struct {
	ID            string          `json:"id"`
	ProviderID    string          `json:"provider_id"`
	DisplayID     string          `json:"display_id"`
	Title         string          `json:"title"`
	Class         string          `json:"class"`
	Kind          string          `json:"kind"`
	TextScore     float64         `json:"text_score"`
	MatcherScore  int             `json:"matcher_score"`
	EffectiveD    float64         `json:"effective_d"`
	FrecencyBonus float64         `json:"frecency_bonus"`
	EffectiveQ    float64         `json:"effective_q"`
	QueryBonus    float64         `json:"query_bonus"`
	FinalScore    float64         `json:"final_score"`
	Repair        bool            `json:"repair"`
	RepairKind    string          `json:"repair_kind,omitempty"`
	EditDistance  int             `json:"edit_distance"`
	Fallback      string          `json:"fallback"`
	AliasMatch    AliasMatch      `json:"alias_match"`
	AliasLength   int             `json:"alias_length,omitempty"`
	LegacyCount   int64           `json:"legacy_count"`
	TypeRank      int             `json:"type_rank"`
	TieKeys       []string        `json:"tie_keys"`
	Tokens        []TokenEvidence `json:"tokens"`
}

// TokenEvidence is the selected actual field match for a distinct query token.
type TokenEvidence struct {
	Token        string    `json:"token"`
	Field        FieldKind `json:"field"`
	Value        string    `json:"value"`
	Match        string    `json:"match"`
	MatcherScore int       `json:"matcher_score"`
	TextScore    float64   `json:"text_score"`
	EditDistance int       `json:"edit_distance"`
	MatchedValue string    `json:"matched_value,omitempty"`
}

// NewIndex builds an immutable index. Search retains original-order ties for the laboratory;
// SearchWithUsage applies product type/name/identity ties and legacy empty-query usage.
func NewIndex(records []Record, policy Policy) *Index {
	if policy.ResultLimit <= 0 || policy.Normalize == nil {
		panic("search: policy requires a positive result limit and a normalizer")
	}
	i := &Index{records: make([]indexedRecord, len(records)), policy: policy}
	nameCounts := make(map[string]int)
	for n, r := range records {
		fields := r.Fields
		if fields == nil {
			fields = []Field{
				{Kind: FieldName, Value: r.Title},
				{Kind: FieldSubtitle, Value: r.Subtitle},
			}
		}
		item := indexedRecord{record: r, titleLower: policy.Normalize(r.Title), ordinal: n}
		item.record.TitleRanges, item.record.AliasRanges = nil, nil
		seen := make(map[Field]struct{}, len(fields))
		for _, field := range fields {
			value := policy.Normalize(field.Value)
			key := Field{Kind: field.Kind, Value: value}
			if _, exists := seen[key]; exists || value == "" {
				continue
			}
			seen[key] = struct{}{}
			priority, fieldPolicy := policy.fieldPolicy(field.Kind)
			if fieldPolicy.Operations == 0 {
				continue
			}
			original := originalValue(field.Value)
			words, acronym := prepareWords(original, policy.Normalize, fieldPolicy.Operations.allows(MatchAcronym))
			if fieldPolicy.Operations.allows(MatchSubsequence) {
				item.names = append(item.names, len(item.fields))
				nameCounts[original]++
			}
			item.fields = append(item.fields, indexedField{
				kind: field.Kind, original: original, normalized: value, runes: utf8.RuneCountInString(value),
				words: words, acronym: acronym, priority: priority, policy: fieldPolicy,
			})
			if field.Kind == FieldName && field.Value == r.Title {
				item.fields[len(item.fields)-1].titleMap = mapTitle(r.Title, policy.Normalize)
			}
		}
		item.record.Fields = slices.Clone(r.Fields)
		i.maxFields = max(i.maxFields, len(item.fields))
		i.records[n] = item
	}
	for n := range i.records {
		for _, f := range i.records[n].names {
			field := &i.records[n].fields[f]
			field.sharedFuzzy = nameCounts[field.original] > 1
		}
	}
	return i
}

// DeduplicateFields removes empty and normalized equivalent values within each kind.
// It compacts the caller-owned slice in place and preserves the first original value.
func DeduplicateFields(fields []Field) []Field {
	seen := make(map[Field]struct{}, len(fields))
	n := 0
	for _, field := range fields {
		key := Field{Kind: field.Kind, Value: normalize(field.Value)}
		if key.Value == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		fields[n] = field
		n++
	}
	clear(fields[n:])
	return fields[:n]
}

type candidate struct {
	item        *indexedRecord
	quality     quality
	effectiveD  float64
	effectiveQ  float64
	count       int64
	usage       bool
	alias       AliasMatch
	aliasLength int
	textMatch   bool
	evidence    []TokenEvidence
	ranges      []TextRange
	layout      bool
	fallback    bool
}

type worstHeap []candidate

func (h worstHeap) Len() int { return len(h) }

// Worse candidates are kept at the root so a better match can replace it.
func (h worstHeap) Less(a, b int) bool { return better(h[b], h[a]) }
func (h worstHeap) Swap(a, b int)      { h[a], h[b] = h[b], h[a] }
func (h *worstHeap) Push(value any) {
	item, ok := value.(candidate)
	if !ok {
		panic("search: invalid heap item")
	}
	*h = append(*h, item)
}

func (h *worstHeap) Pop() any {
	old := *h
	last := len(old) - 1
	item := old[last]
	*h = old[:last]
	return item
}

func better(a, b candidate) bool {
	if a.alias != b.alias {
		return a.alias > b.alias
	}
	if a.alias == PrefixAliasMatch && a.aliasLength != b.aliasLength {
		return a.aliasLength < b.aliasLength
	}
	if a.textMatch != b.textMatch {
		return a.textMatch
	}
	if a.fallback && b.fallback {
		if order := fallbackTier(a) - fallbackTier(b); order != 0 {
			return order < 0
		}
	}
	if order := compareQuality(a.quality, b.quality); order != 0 {
		return order < 0
	}
	if a.usage {
		if (a.alias != NoAliasMatch || a.quality.class == 0) && a.count != b.count {
			return a.count > b.count
		}
		if a.alias == NoAliasMatch && a.quality.class != 0 &&
			typeRank(a.item.record.Type) != typeRank(b.item.record.Type) {
			return typeRank(a.item.record.Type) < typeRank(b.item.record.Type)
		}
		if a.item.titleLower != b.item.titleLower {
			return a.item.titleLower < b.item.titleLower
		}
		if a.item.record.ProviderID != b.item.record.ProviderID {
			return a.item.record.ProviderID < b.item.record.ProviderID
		}
		if a.item.record.DisplayID != b.item.record.DisplayID {
			return a.item.record.DisplayID < b.item.record.DisplayID
		}
		return a.item.record.ID < b.item.record.ID
	}
	if a.item.ordinal != b.item.ordinal {
		return a.item.ordinal < b.item.ordinal
	}
	return a.item.record.ID < b.item.record.ID
}

func typeRank(kind string) int {
	switch kind {
	case "Application":
		return 0
	case "Command":
		return 1
	default:
		return 2
	}
}

// Search matches every normalized query token against independent typed values.
func (i *Index) Search(ctx context.Context, query string) []Record {
	return i.search(ctx, query, Personalization{}, false, "", nil, nil, nil)
}

func (i *Index) SearchWithUsage(ctx context.Context, query string, personalization Personalization) []Record {
	return i.search(ctx, query, personalization, true, "", nil, nil, nil)
}

func (i *Index) SearchWithAliases(
	ctx context.Context, query, aliasKey string, personalization Personalization, aliases AliasLookup,
) []Record {
	return i.search(ctx, query, personalization, true, aliasKey, aliases, nil, nil)
}

// SearchWithAliasesWhere limits matching and correction admission to eligible records.
func (i *Index) SearchWithAliasesWhere(
	ctx context.Context, query, aliasKey string, personalization Personalization, aliases AliasLookup,
	eligible func(Record) bool,
) []Record {
	return i.search(ctx, query, personalization, true, aliasKey, aliases, eligible, nil)
}

func (i *Index) Explain(ctx context.Context, query, aliasKey string, personalization Personalization,
	aliases AliasLookup,
) ([]Record, []Explanation) {
	var explanations []Explanation
	rows := i.search(ctx, query, personalization, true, aliasKey, aliases, nil, &explanations)
	return rows, explanations
}

func (i *Index) search(
	ctx context.Context, query string, personalization Personalization, useUsage bool, aliasKey string,
	aliases AliasLookup, eligible func(Record) bool, explanations *[]Explanation,
) []Record {
	if i == nil {
		return nil
	}
	originalQuery := query
	fullQuery, query, tokens := i.prepareQuery(query)
	scratch := scoreScratch{
		matrix: make([]tokenQuality, len(tokens)*i.maxFields),
		chosen: make([]tokenQuality, len(tokens)),
	}
	if ctx.Err() != nil {
		return nil
	}
	if len(tokens) == 0 && !useUsage && aliasKey == "" {
		n := min(len(i.records), i.policy.ResultLimit)
		out := make([]Record, n)
		for j := range n {
			out[j] = i.records[j].record
			out[j].Fields = slices.Clone(out[j].Fields)
		}
		return out
	}
	typoEnabled := false
	for _, token := range tokens {
		typoEnabled = typoEnabled || token.edits > 0
	}
	canRepair := len(tokens) != 0 && (i.policy.LayoutEnabled || typoEnabled) &&
		!personalization.DisableLayout && !layoutURL(originalQuery)
	strongLiteral := false
	if canRepair {
		strongLiteral = i.hasStrongLiteral(ctx, fullQuery, query, tokens, aliasKey, aliases, eligible, &scratch)
	}
	scratch.allowTypos = canRepair && !strongLiteral && typoEnabled
	repairFound := false
	matches := make(worstHeap, 0, min(len(i.records), i.policy.ResultLimit))
	for n := range i.records {
		if ctx.Err() != nil {
			return nil
		}
		item := &i.records[n]
		if eligible != nil && !eligible(item.record) {
			continue
		}
		textQuality, ok := quality{}, len(tokens) == 0
		scratch.ranges = scratch.ranges[:0]
		var evidence []TokenEvidence
		if len(tokens) != 0 {
			textQuality, evidence, ok = i.scoreRecord(
				ctx, item, fullQuery, query, tokens, &scratch, explanations != nil,
			)
		}
		repairFound = repairFound || ok && textQuality.class == 8
		aliasMatch, aliasLength := NoAliasMatch, 0
		if aliasKey != "" && aliases != nil {
			if alias, found := aliases(item.record); found && alias.Key != "" {
				if alias.Key == aliasKey {
					aliasMatch, aliasLength = ExactAliasMatch, alias.Length
				} else if strings.HasPrefix(alias.Key, aliasKey) {
					aliasMatch, aliasLength = PrefixAliasMatch, alias.Length
				}
				if explanations != nil && aliasMatch != NoAliasMatch {
					evidence = append(evidence, TokenEvidence{
						Token: aliasKey, Field: "user-alias",
						Value: alias.Key, Match: "strict-alias",
					})
				}
			}
		}
		if !ok && aliasMatch == NoAliasMatch {
			continue
		}
		d := 0.0
		q := 0.0
		if useUsage && aliasMatch == NoAliasMatch && ok && textQuality.class >= 3 && textQuality.class <= 8 {
			if textQuality.class <= 7 && personalization.QueryStrength != nil {
				q = personalization.QueryStrength(item.record)
				textQuality.queryBonus = min(3*q, 12)
			}
			d = frecency.Effective(personalization.Frecency[item.record.ID], personalization.NowMS)
			textQuality.frecencyBonus = min(2*(d/(d+3)), math.Nextafter(2, 0))
		}
		count := int64(0)
		if aliasMatch != NoAliasMatch || textQuality.class == 0 {
			count = personalization.Counts[item.record.ID]
		}
		match := candidate{
			item: item, quality: textQuality, effectiveD: d, effectiveQ: q, count: count, usage: useUsage,
			alias: aliasMatch, aliasLength: aliasLength, textMatch: ok, evidence: evidence, ranges: scratch.ranges,
			fallback: canRepair && !strongLiteral,
		}
		if aliasMatch != NoAliasMatch || ok && textQuality.class >= 3 && textQuality.class <= 5 {
			strongLiteral = true
		}
		matches.offer(match, i.policy.ResultLimit)
	}
	fallbackState := "suppressed-strong-literal"
	if !strongLiteral && len(tokens) != 0 {
		for n := range matches {
			matches[n].fallback = true
		}
		fallbackState = "excluded"
		if canRepair {
			var corrected worstHeap
			if i.policy.LayoutEnabled {
				corrected = i.layoutMatches(ctx, originalQuery, useUsage, explanations != nil, eligible)
			}
			if repairFound || len(corrected) != 0 {
				if personalization.LayoutAllowed != nil && !personalization.LayoutAllowed(ctx, originalQuery) {
					// A lazy special-mode veto must restore literal descriptions replaced by title repairs.
					personalization.DisableLayout = true
					return i.search(
						ctx, originalQuery, personalization, useUsage, aliasKey, aliases, eligible, explanations,
					)
				}
				fallbackState = "used"
				matches = mergeLayout(matches, corrected, i.policy.ResultLimit)
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	sortCandidates(matches)
	out := make([]Record, len(matches))
	if explanations != nil {
		*explanations = make([]Explanation, len(matches))
	}
	for n, match := range matches {
		out[n] = match.item.record
		out[n].Fields = slices.Clone(out[n].Fields)
		out[n].TitleRanges = match.ranges
		out[n].AliasMatch = match.alias
		out[n].RelevanceClass = match.quality.class
		out[n].RepairKind = repairKind(match)
		out[n].Repair = out[n].RepairKind != ""
		switch match.alias {
		case ExactAliasMatch:
			out[n].RelevanceClass = 1
		case PrefixAliasMatch:
			out[n].RelevanceClass = 2
		}
		if explanations != nil {
			(*explanations)[n] = explainCandidate(match)
			(*explanations)[n].Fallback = fallbackState
		}
	}
	return out
}

// hasStrongLiteral establishes correction admission without subsequence or edit work.
func (i *Index) hasStrongLiteral(
	ctx context.Context, full, distinct string, tokens []queryToken, aliasKey string,
	aliases AliasLookup, eligible func(Record) bool, scratch *scoreScratch,
) bool {
	scratch.strongOnly = true
	defer func() { scratch.strongOnly = false }()
	for n := range i.records {
		if ctx.Err() != nil {
			return false
		}
		item := &i.records[n]
		if eligible != nil && !eligible(item.record) {
			continue
		}
		if aliasKey != "" && aliases != nil {
			if alias, found := aliases(item.record); found && alias.Key != "" &&
				strings.HasPrefix(alias.Key, aliasKey) {
				return true
			}
		}
		if _, _, found := i.scoreRecord(ctx, item, full, distinct, tokens, scratch, false); found {
			return true
		}
	}
	return false
}

func (h *worstHeap) offer(match candidate, limit int) {
	if len(*h) < limit {
		match.ranges = slices.Clone(match.ranges)
		*h = append(*h, match)
		heap.Fix(h, len(*h)-1)
	} else if better(match, (*h)[0]) {
		match.ranges = append((*h)[0].ranges[:0], match.ranges...)
		(*h)[0] = match
		heap.Fix(h, 0)
	}
}

func sortCandidates(matches []candidate) {
	slices.SortFunc(matches, func(a, b candidate) int {
		if better(a, b) {
			return -1
		}
		if better(b, a) {
			return 1
		}
		return 0
	})
}

func (i *Index) prepareQuery(query string) (string, string, []queryToken) {
	query = i.policy.Normalize(query)
	fullQuery := query
	parts := strings.Fields(query)
	tokens := make([]queryToken, 0, len(parts))
	for _, part := range parts {
		if slices.ContainsFunc(tokens, func(token queryToken) bool { return token.text == part }) {
			continue
		}
		parts[len(tokens)] = part
		length := utf8.RuneCountInString(part)
		tokens = append(tokens, queryToken{text: part, runes: length, edits: i.policy.Typo.budget(length)})
	}
	if len(tokens) != len(parts) {
		query = strings.Join(parts[:len(tokens)], " ")
	}
	return fullQuery, query, tokens
}

func explainCandidate(match candidate) Explanation {
	class := match.quality.class
	kind := match.quality.reason
	switch match.alias {
	case ExactAliasMatch:
		class, kind = 1, "exact-alias"
	case PrefixAliasMatch:
		class, kind = 2, "alias-prefix"
	}
	label := "home"
	if class > 0 {
		label = [...]string{"", "R1", "R2", "R3", "R4", "R5", "R6", "R7", "repair"}[class]
	}
	r := &match.item.record
	count := int64(0)
	if match.alias != NoAliasMatch || class == 0 {
		count = match.count
	}
	return Explanation{
		ID: r.ID, ProviderID: r.ProviderID, DisplayID: r.DisplayID, Title: r.Title,
		Class: label, Kind: kind, TextScore: match.quality.textScore, MatcherScore: match.quality.matcherScore,
		EffectiveD: match.effectiveD, FrecencyBonus: match.quality.frecencyBonus,
		EffectiveQ: match.effectiveQ, QueryBonus: match.quality.queryBonus,
		FinalScore: match.quality.finalScore(), Repair: repairKind(match) != "", RepairKind: repairKind(match),
		EditDistance: match.quality.distance,
		AliasMatch:   match.alias, AliasLength: match.aliasLength,
		LegacyCount: count, TypeRank: typeRank(r.Type),
		TieKeys: []string{r.Type, match.item.titleLower, r.ProviderID, r.DisplayID, r.ID}, Tokens: match.evidence,
	}
}

// Update is the result delivered to the GUI owner thread.
type Update struct {
	Generation uint64
	Query      string
	Records    []Record
	Received   time.Time
}

type request struct {
	generation uint64
	query      string
	received   time.Time
	ctx        context.Context
	cancel     context.CancelFunc
}

// Stats reports current worker, pending-request, and queued-delivery occupancy.
// Each value is a snapshot and is either zero or one.
type Stats struct {
	Active, Pending, Delivery int
}

// Controller runs at most one Find call at a time and coalesces pending requests
// and GUI deliveries. Submit, Stop, and apply are called on the GUI owner thread.
type Controller struct {
	find  Find
	post  func(func())
	apply func(Update)

	mu           sync.Mutex
	cond         *sync.Cond
	generation   uint64
	pending      *request
	activeCancel context.CancelFunc
	stopped      bool
	done         chan struct{}
	mailbox      *Update
	posted       bool
}

// NewController starts a single worker without issuing a search.
func NewController(find Find, post func(func()), apply func(Update)) *Controller {
	c := &Controller{find: find, post: post, apply: apply, done: make(chan struct{})}
	c.cond = sync.NewCond(&c.mu)
	go c.run()
	return c
}

// Submit cancels superseded work and replaces any not-yet-started request.
// The receipt timestamp is captured before the worker can begin processing it.
func (c *Controller) Submit(query string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return c.generation
	}
	c.generation++
	if c.activeCancel != nil {
		c.activeCancel()
	}
	if c.pending != nil {
		c.pending.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.pending = &request{
		generation: c.generation, query: query, received: time.Now(), ctx: ctx, cancel: cancel,
	}
	c.cond.Signal()
	return c.generation
}

func (c *Controller) run() {
	defer close(c.done)
	for {
		c.mu.Lock()
		for c.pending == nil && !c.stopped {
			c.cond.Wait()
		}
		if c.stopped {
			c.mu.Unlock()
			return
		}
		req := c.pending
		c.pending = nil
		c.activeCancel = req.cancel
		c.mu.Unlock()

		// There is deliberately only one worker: even a Find that ignores
		// cancellation cannot overlap newer work. Generation checks below and
		// at delivery suppress obsolete results and queued GUI callbacks.
		records := c.find(req.ctx, req.query)
		req.cancel()

		c.mu.Lock()
		c.activeCancel = nil
		if !c.stopped && req.generation == c.generation {
			update := Update{
				Generation: req.generation, Query: req.query,
				Records: records, Received: req.received,
			}
			c.enqueueLocked(update)
		}
		c.mu.Unlock()
	}
}

func (c *Controller) enqueueLocked(update Update) {
	c.mailbox = &update
	if c.posted {
		return
	}
	c.posted = true
	c.post(func() { c.deliver() })
}

func (c *Controller) deliver() {
	c.mu.Lock()
	if c.stopped {
		c.mailbox = nil
		c.posted = false
		c.mu.Unlock()
		return
	}
	update := c.mailbox
	c.mailbox = nil
	c.posted = false
	valid := update != nil && update.Generation == c.generation
	c.mu.Unlock()
	if valid {
		c.apply(*update)
	}
}

// Stop cancels outstanding work and joins the worker. Already queued GUI callbacks
// become no-ops. It must be called from the GUI owner thread.
func (c *Controller) Stop() {
	c.mu.Lock()
	if !c.stopped {
		c.stopped = true
		if c.activeCancel != nil {
			c.activeCancel()
		}
		if c.pending != nil {
			c.pending.cancel()
			c.pending = nil
		}
		c.mailbox = nil
		c.cond.Broadcast()
	}
	c.mu.Unlock()
	<-c.done
}

// Stats returns a thread-safe snapshot of outstanding work.
func (c *Controller) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := Stats{}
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
