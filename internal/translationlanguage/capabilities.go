package translationlanguage

import (
	"fmt"
	"sort"
	"strings"
)

// Capabilities is a static adapter snapshot. Sources and Targets are canonical language IDs.
type Capabilities struct {
	// Sources lists canonical IDs accepted as explicit sources.
	Sources []string
	// Targets lists canonical IDs accepted as targets.
	Targets       []string
	sourceSet     map[string]struct{}
	targetSet     map[string]struct{}
	sourceCodes   map[string]string
	targetCodes   map[string]string
	sourceMatches map[string]string
	autoTargets   map[string]struct{}
}

// Definition is the serializable form of an adapter capability snapshot.
type Definition struct {
	SourceCodes     map[string]string `json:"source_codes"`
	TargetCodes     map[string]string `json:"target_codes"`
	NormalizeSource map[string]string `json:"normalize_source"`
	NormalizeTarget map[string]string `json:"normalize_target"`
	SourceMatches   map[string]string `json:"source_matches"`
	AutoTargets     []string          `json:"auto_targets"`
}

var providerSets = map[string]Capabilities{
	"google": makeCapabilities(
		googleEndpointCodes, googleEndpointCodes,
		map[string]string{"zh-hans": "zh", "zh-hant": "zh-TW"},
		map[string]string{"zh-hans": "zh", "zh-hant": "zh-TW"}, nil, nil, nil, true,
	),
	"yandex": makeCapabilities(
		yandexEndpointCodes, yandexEndpointCodes,
		map[string]string{"zh": "zh-CN", "zh-hans": "zh-CN", "pt-br": "pt", "pt-pt": "pt-PT"},
		map[string]string{"zh": "zh-CN", "zh-hans": "zh-CN", "pt": "pt", "pt-br": "pt", "pt-pt": "pt-PT"},
		map[string]string{"zh": "zh-hans", "pt": "pt-pt", "pt-br": "pt-br"},
		map[string]string{"pt-br": "pt-br", "zh": "zh-hans"},
		map[string]string{"pt-br": "pt"}, true,
	),
	"microsoft": makeCapabilities(
		bingEndpointCodes, bingEndpointCodes,
		map[string]string{"zh-hans": "zh-Hans", "zh-hant": "zh-Hant", "pt-pt": "pt-PT"},
		map[string]string{"zh-hans": "zh-Hans", "zh-hant": "zh-Hant", "pt-pt": "pt-PT"},
		nil, nil, nil, true,
	),
	"deepl": makeCapabilities(
		deeplSourceCodes, deeplTargetCodes,
		map[string]string{
			"en-us": "en-US", "en-gb": "en-GB", "pt-br": "pt-BR", "pt-pt": "pt-PT",
			"zh-hans": "zh", "zh-hant": "zh", "zh": "zh",
		},
		map[string]string{
			"en": "en-US", "en-us": "en-US", "en-gb": "en-GB",
			"pt": "pt-BR", "pt-br": "pt-BR", "pt-pt": "pt-PT",
			"zh": "zh-Hans", "zh-hans": "zh-Hans", "zh-hant": "zh-Hant",
		},
		nil, nil, map[string]string{"en-us": "en"}, true,
	),
}

// ForProvider returns the static capability snapshot for a provider ID.
func ForProvider(id string) Capabilities {
	c := providerSets[strings.ToLower(strings.TrimSpace(id))]
	c.Sources = append([]string(nil), c.Sources...)
	c.Targets = append([]string(nil), c.Targets...)
	return c
}

// Clone returns an independent copy of the snapshot.
func (c Capabilities) Clone() Capabilities {
	c.Sources = append([]string(nil), c.Sources...)
	c.Targets = append([]string(nil), c.Targets...)
	return c
}

// Definition returns a defensive serializable copy of the snapshot.
func (c Capabilities) Definition() Definition {
	d := Definition{
		SourceCodes: map[string]string{}, TargetCodes: map[string]string{},
		NormalizeSource: map[string]string{}, NormalizeTarget: map[string]string{},
		SourceMatches: map[string]string{}, AutoTargets: make([]string, 0, len(c.autoTargets)),
	}
	for id := range c.sourceSet {
		code := c.sourceCodes[id]
		if code == "" {
			code = id
		}
		d.SourceCodes[id] = code
	}
	for id := range c.targetSet {
		code := c.targetCodes[id]
		if code == "" {
			code = id
		}
		d.TargetCodes[id] = code
	}
	for key, value := range c.sourceCodes {
		if strings.HasPrefix(key, "response:") {
			d.NormalizeSource[strings.TrimPrefix(key, "response:")] = value
		}
	}
	for key, value := range c.targetCodes {
		if strings.HasPrefix(key, "response:") {
			d.NormalizeTarget[strings.TrimPrefix(key, "response:")] = value
		}
	}
	for key, value := range c.sourceMatches {
		d.SourceMatches[key] = value
	}
	for id := range c.autoTargets {
		d.AutoTargets = append(d.AutoTargets, id)
	}
	sort.Strings(d.AutoTargets)
	return d
}

// NewCapabilities validates and constructs an independent capability snapshot.
func NewCapabilities(d Definition) (Capabilities, error) {
	validIDs := func(codes map[string]string) bool {
		if len(codes) == 0 {
			return false
		}
		for id, wire := range codes {
			if id == "" || Canonical(id) != id || wire == "" || strings.TrimSpace(wire) != wire {
				return false
			}
			for _, r := range wire {
				if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
					return false
				}
			}
		}
		return true
	}
	if !validIDs(d.SourceCodes) || !validIDs(d.TargetCodes) {
		return Capabilities{}, fmt.Errorf("invalid source or target codes")
	}
	for key, value := range d.NormalizeSource {
		if key == "" || Canonical(key) != key || Canonical(value) != value || value == "" {
			return Capabilities{}, fmt.Errorf("invalid source normalization")
		}
	}
	for key, value := range d.NormalizeTarget {
		if key == "" || Canonical(key) != key || Canonical(value) != value || value == "" {
			return Capabilities{}, fmt.Errorf("invalid target normalization")
		}
	}
	for actual, requested := range d.SourceMatches {
		if actual == requested || Canonical(actual) != actual || Canonical(requested) != requested {
			return Capabilities{}, fmt.Errorf("invalid source match")
		}
		if _, ok := d.SourceCodes[actual]; !ok {
			return Capabilities{}, fmt.Errorf("invalid source match")
		}
		if _, ok := d.SourceCodes[requested]; !ok {
			return Capabilities{}, fmt.Errorf("invalid source match")
		}
	}
	coherent := func(codes, normalization, matches map[string]string, sources bool) bool {
		for id, wire := range codes {
			wireID := Canonical(wire)
			if wireID == id || normalization[wireID] == id || normalization[id] == wireID ||
				strings.HasPrefix(id, wireID+"-") || strings.HasPrefix(wireID, id+"-") {
				continue
			}
			if sources && matches[id] == wireID {
				continue
			}
			if !sources {
				return false
			}
			valid := false
			for other, otherWire := range codes {
				if strings.EqualFold(wire, otherWire) && matches[id] == other {
					valid = true
					break
				}
			}
			if !valid {
				return false
			}
		}
		return true
	}
	if !coherent(d.SourceCodes, d.NormalizeSource, d.SourceMatches, true) ||
		!coherent(d.TargetCodes, d.NormalizeTarget, nil, false) {
		return Capabilities{}, fmt.Errorf("incoherent language code mapping")
	}
	c := Capabilities{
		Sources: make([]string, 0, len(d.SourceCodes)), Targets: make([]string, 0, len(d.TargetCodes)),
		sourceSet: map[string]struct{}{}, targetSet: map[string]struct{}{},
		sourceCodes: map[string]string{}, targetCodes: map[string]string{},
		sourceMatches: map[string]string{}, autoTargets: map[string]struct{}{},
	}
	for id, wire := range d.SourceCodes {
		c.Sources = append(c.Sources, id)
		c.sourceSet[id] = struct{}{}
		c.sourceCodes[id] = wire
	}
	for id, wire := range d.TargetCodes {
		c.Targets = append(c.Targets, id)
		c.targetSet[id] = struct{}{}
		c.targetCodes[id] = wire
	}
	for key, value := range d.NormalizeSource {
		c.sourceCodes["response:"+key] = value
	}
	for key, value := range d.NormalizeTarget {
		c.targetCodes["response:"+key] = value
	}
	for actual, requested := range d.SourceMatches {
		c.sourceMatches[actual] = requested
	}
	for _, id := range d.AutoTargets {
		if _, ok := c.targetSet[id]; !ok {
			return Capabilities{}, fmt.Errorf("invalid automatic target")
		}
		if _, exists := c.autoTargets[id]; exists {
			return Capabilities{}, fmt.Errorf("duplicate automatic target")
		}
		c.autoTargets[id] = struct{}{}
	}
	sort.Strings(c.Sources)
	sort.Strings(c.Targets)
	return c, nil
}

func makeCapabilities(
	sourceCatalog, targetCatalog string,
	sourceMap, targetMap, normalizeSource, normalizeTarget, sourceMatches map[string]string,
	auto bool,
) Capabilities {
	sources, targets := strings.Fields(sourceCatalog), strings.Fields(targetCatalog)
	if sourceMap == nil {
		sourceMap = map[string]string{}
	}
	if targetMap == nil {
		targetMap = map[string]string{}
	}
	if normalizeSource == nil {
		normalizeSource = map[string]string{}
	}
	if normalizeTarget == nil {
		normalizeTarget = map[string]string{}
	}
	c := Capabilities{
		Sources: sources, Targets: targets,
		sourceSet:   make(map[string]struct{}, len(sources)),
		targetSet:   make(map[string]struct{}, len(targets)),
		sourceCodes: sourceMap, targetCodes: targetMap, sourceMatches: sourceMatches,
		autoTargets: make(map[string]struct{}),
	}
	for i, wire := range sources {
		code := Canonical(wire)
		c.Sources[i] = code
		c.sourceSet[code] = struct{}{}
		if c.sourceCodes[code] == "" {
			c.sourceCodes[code] = wire
		}
	}
	for i, wire := range targets {
		code := Canonical(wire)
		c.Targets[i] = code
		c.targetSet[code] = struct{}{}
		if c.targetCodes[code] == "" {
			c.targetCodes[code] = wire
		}
		if auto {
			c.autoTargets[code] = struct{}{}
		}
	}
	for code, result := range normalizeSource {
		c.sourceCodes["response:"+code] = result
	}
	for code, result := range normalizeTarget {
		c.targetCodes["response:"+code] = result
	}
	return c
}

// SupportsSource reports whether the provider accepts the explicit source language.
func (c Capabilities) SupportsSource(code string) bool {
	_, ok := c.sourceSet[Canonical(code)]
	return ok
}

// SupportsTarget reports whether the provider accepts the target language.
func (c Capabilities) SupportsTarget(code string) bool {
	_, ok := c.targetSet[Canonical(code)]
	return ok
}

// SupportsPair reports support for distinct source and target languages.
func (c Capabilities) SupportsPair(source, target string) bool {
	s, t := Canonical(source), Canonical(target)
	if s == "" || t == "" || c.SameLanguage(s, t) {
		return false
	}
	_, sourceOK := c.sourceSet[s]
	_, targetOK := c.targetSet[t]
	return sourceOK && targetOK
}

// SupportsAutoDetectTo reports whether automatic source detection accepts this target.
func (c Capabilities) SupportsAutoDetectTo(target string) bool {
	_, ok := c.autoTargets[Canonical(target)]
	return ok
}

// SameLanguage reports whether provider-specific request codes have the same language identity.
func (c Capabilities) SameLanguage(source, target string) bool {
	s, t := Canonical(source), Canonical(target)
	if s == "" || t == "" {
		return false
	}
	if s == t {
		return true
	}
	sourceCode, targetCode := c.SourceCode(s), c.TargetCode(t)
	return sourceCode != "" && targetCode != "" && strings.EqualFold(sourceCode, targetCode)
}

// MatchesSource reports whether actual response metadata matches an explicit source request.
// Provider-specific source equivalences do not affect language-pair checks.
func (c Capabilities) MatchesSource(requested, actual string) bool {
	r, a := Canonical(requested), Canonical(actual)
	if r == "" || a == "" {
		return false
	}
	if r == a || c.sourceMatches[a] == r {
		return true
	}
	requestedCode, actualCode := c.SourceCode(r), c.SourceCode(a)
	return requestedCode != "" && actualCode != "" && strings.EqualFold(requestedCode, actualCode)
}

// SourceCode maps a canonical source ID to its adapter request code.
func (c Capabilities) SourceCode(canonical string) string {
	id := Canonical(canonical)
	if _, ok := c.sourceSet[id]; !ok {
		return ""
	}
	if wire := c.sourceCodes[id]; wire != "" {
		return wire
	}
	return id
}

// TargetCode maps a canonical target ID to its adapter request code.
func (c Capabilities) TargetCode(canonical string) string {
	id := Canonical(canonical)
	if _, ok := c.targetSet[id]; !ok {
		return ""
	}
	if wire := c.targetCodes[id]; wire != "" {
		return wire
	}
	return id
}

// NormalizeSource maps response metadata to a canonical source ID.
func (c Capabilities) NormalizeSource(wire string) string {
	id := Canonical(wire)
	if normalized := c.sourceCodes["response:"+id]; normalized != "" {
		return normalized
	}
	return id
}

// NormalizeTarget maps response metadata to a canonical target ID.
func (c Capabilities) NormalizeTarget(wire string) string {
	id := Canonical(wire)
	if normalized := c.targetCodes["response:"+id]; normalized != "" {
		return normalized
	}
	return id
}
