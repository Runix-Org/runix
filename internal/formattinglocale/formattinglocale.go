// Package formattinglocale owns formatting locale choices and preference policy.
package formattinglocale

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"runix/internal/preferences"

	"golang.org/x/text/language"
)

// Formatter renders human-facing values without changing their underlying values.
type Formatter interface {
	Date(time.Time) string
	DateTime(time.Time, bool) string
	// CompactDateTime formats localized short civil date and time without zone or seconds.
	CompactDateTime(time.Time) string
	Number(float64, int) string
	Integer(int64) string
	Unsigned(uint64) string
	Percent(float64, int) string
	ParseNumber(string) (float64, error)
}

const (
	system        = "system"
	preferenceKey = "formatting_locale"
)

// Choice describes one supported regional locale and its searchable names.
type Choice struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Search string `json:"search"`
}

// Catalog contains supported canonical locales, independent of Qt.
type Catalog struct {
	choices   []Choice
	supported map[string]struct{}
}

// NewCatalog deduplicates supported identifiers and sorts them by English label.
func NewCatalog(choices []Choice) *Catalog {
	byCode := make(map[string]Choice, len(choices)+1)
	for _, choice := range choices {
		tag, err := language.Parse(choice.Code)
		if err != nil || choice.Label == "" {
			continue
		}
		code := tag.String()
		if code == "" || code == system {
			continue
		}
		choice.Code = code
		if prev, ok := byCode[code]; !ok || choice.Label < prev.Label {
			byCode[code] = choice
		}
	}
	catalog := &Catalog{supported: make(map[string]struct{}, len(byCode))}
	catalog.choices = append(catalog.choices, Choice{Code: system, Label: "System", Search: "System system locale"})
	for _, choice := range byCode {
		catalog.choices = append(catalog.choices, choice)
		catalog.supported[choice.Code] = struct{}{}
	}
	sort.Slice(catalog.choices[1:], func(i, j int) bool {
		a, b := catalog.choices[i+1], catalog.choices[j+1]
		if a.Label != b.Label {
			return a.Label < b.Label
		}
		return a.Code < b.Code
	})
	return catalog
}

// Choices returns a defensive copy, with System first.
func (c *Catalog) Choices() []Choice {
	if c == nil {
		return nil
	}
	return append([]Choice(nil), c.choices...)
}

// Validate checks a canonical supported regional ID.
func (c *Catalog) Validate(code string) error {
	if c == nil {
		return fmt.Errorf("formatting locale catalog is unavailable")
	}
	if code == system {
		return nil
	}
	if _, ok := c.supported[code]; !ok {
		return fmt.Errorf("unsupported formatting locale %q", code)
	}
	return nil
}

// Resolve normalizes POSIX or BCP-47 identifiers only when the catalog supports the result.
func (c *Catalog) Resolve(code string) (string, error) {
	raw := strings.TrimSpace(code)
	if raw == "" {
		return "", fmt.Errorf("empty formatting locale")
	}
	modifier := ""
	if base, suffix, found := strings.Cut(raw, "@"); found {
		raw, modifier = base, strings.ToLower(suffix)
	}
	if encoding := strings.IndexByte(raw, '.'); encoding >= 0 {
		raw = raw[:encoding]
	}
	if strings.EqualFold(raw, "C") || strings.EqualFold(raw, "POSIX") {
		if modifier != "" {
			return "", fmt.Errorf("unsupported locale modifier %q", modifier)
		}
		return "C", nil
	}
	raw = strings.ReplaceAll(raw, "_", "-")
	if modifier != "" {
		var script string
		switch modifier {
		case "latin":
			script = "Latn"
		case "cyrillic":
			script = "Cyrl"
		default:
			return "", fmt.Errorf("unsupported locale modifier %q", modifier)
		}
		parts := strings.Split(raw, "-")
		if len(parts) == 1 {
			parts = append(parts, script)
		} else {
			parts = append(parts[:1], append([]string{script}, parts[1:]...)...)
		}
		raw = strings.Join(parts, "-")
	}
	tag, err := language.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid formatting locale %q: %w", code, err)
	}
	canonical := tag.String()
	if _, ok := c.supported[canonical]; ok {
		return canonical, nil
	}
	return "", fmt.Errorf("unsupported formatting locale %q", code)
}

// Environment is the immutable process-start locale snapshot.
type Environment struct{ LCAll, Time, Numeric, Monetary, Lang string }

// CaptureEnvironment captures locale inputs before native initialization.
func CaptureEnvironment() Environment {
	return Environment{
		os.Getenv("LC_ALL"), os.Getenv("LC_TIME"), os.Getenv("LC_NUMERIC"),
		os.Getenv("LC_MONETARY"), os.Getenv("LANG"),
	}
}

// Policy contains independently resolved category IDs.
type Policy struct {
	Time     string `json:"time"`
	Numeric  string `json:"numeric"`
	Monetary string `json:"monetary"`
}

// Resolve independently applies LC_ALL, category, then LANG; invalid chosen values become C.
func Resolve(catalog *Catalog, code string, env Environment) (Policy, string) {
	if code != system {
		if err := catalog.Validate(code); err != nil {
			return Policy{"C", "C", "C"}, err.Error()
		}
		return Policy{code, code, code}, ""
	}
	resolve := func(category string) (string, string) {
		raw := env.LCAll
		if raw == "" {
			raw = category
		}
		if raw == "" {
			raw = env.Lang
		}
		if raw == "" {
			return "C", ""
		}
		id, err := catalog.Resolve(raw)
		if err != nil {
			return "C", fmt.Sprintf("Could not resolve %s locale %q; using C.", category, raw)
		}
		return id, ""
	}
	var status []string
	t, ts := resolve(env.Time)
	n, ns := resolve(env.Numeric)
	m, ms := resolve(env.Monetary)
	for _, s := range []string{ts, ns, ms} {
		if s != "" {
			status = append(status, s)
		}
	}
	return Policy{t, n, m}, strings.Join(status, " ")
}

// Snapshot describes saved intent and the immutable startup policy.
type Snapshot struct {
	Committed       string `json:"committed"`
	Effective       string `json:"effective"`
	Error           string `json:"error"`
	Busy            bool   `json:"busy"`
	RestartRequired bool   `json:"restart_required"`
	Invalid         bool   `json:"invalid"`
	Categories      Policy `json:"categories"`
	Status          string `json:"status"`
}

// Controller serializes explicit saves while retaining startup categories.
type Controller struct {
	mu                   sync.Mutex
	saveMu               sync.Mutex
	values               preferences.Values
	catalog              *Catalog
	committed, effective string
	invalid, busy        bool
	errText, status      string
	categories           Policy
	environment          Environment
}

// New loads persisted intent without writing defaults.
func New(values preferences.Values, catalog *Catalog, env Environment) *Controller {
	committed, invalid, err := load(values, catalog)
	policyCode := committed
	if invalid {
		policyCode = system
	}
	policy, status := Resolve(catalog, policyCode, env)
	effective := committed
	if invalid {
		effective = system
	}
	return &Controller{
		values: values, catalog: catalog, committed: committed, effective: effective, invalid: invalid,
		errText: errorText(err), categories: policy, status: status, environment: env,
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func load(values preferences.Values, catalog *Catalog) (string, bool, error) {
	settings, err := values.Read()
	if err != nil {
		return system, false, fmt.Errorf("cannot read formatting locale preference: %w", err)
	}
	raw, ok := settings[preferenceKey]
	if !ok {
		return system, false, nil
	}
	var code string
	if err = json.Unmarshal(raw, &code); err != nil {
		return string(raw), true, fmt.Errorf("saved formatting locale is invalid; choose a supported locale")
	}
	if err = catalog.Validate(code); err != nil {
		return code, true, fmt.Errorf("saved formatting locale %q is unsupported; choose a supported locale", code)
	}
	return code, false, nil
}

func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Snapshot{
		Committed: c.committed, Effective: c.effective, Error: c.errText, Busy: c.busy,
		RestartRequired: !c.invalid && c.committed != c.effective,
		Invalid:         c.invalid, Categories: c.categories, Status: c.status,
	}
}
func (c *Controller) Effective() Policy { c.mu.Lock(); defer c.mu.Unlock(); return c.categories }

// Preview resolves any selectable choice against the immutable startup environment.
func (c *Controller) Preview(code string) (Policy, string) {
	return Resolve(c.catalog, code, c.environment)
}

// Save commits validated explicit intent without changing the startup policy.
func (c *Controller) Save(code string) error {
	if err := c.catalog.Validate(code); err != nil {
		return err
	}
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	if code == c.committed && !c.invalid {
		c.mu.Unlock()
		return nil
	}
	c.busy = true
	c.errText = ""
	c.mu.Unlock()
	err := c.values.Update(func(values map[string]json.RawMessage) error {
		encoded, marshalErr := json.Marshal(code)
		if marshalErr != nil {
			return marshalErr
		}
		values[preferenceKey] = encoded
		return nil
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy = false
	if err != nil {
		c.errText = fmt.Sprintf("Could not save formatting locale: %v", err)
		return err
	}
	c.committed = code
	c.invalid = false
	return nil
}
