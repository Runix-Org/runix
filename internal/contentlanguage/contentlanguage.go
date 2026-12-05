// Package contentlanguage owns the independent policy for translated content.
package contentlanguage

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"runix/internal/preferences"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

const Default = "en"

const key = "content_language"

// Choice is one searchable language option.
type Choice struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Search string `json:"search"`
}

var supported, catalogChoices = buildCatalog()

func buildCatalog() (map[string]struct{}, []Choice) {
	english := display.English.Languages()
	result := make(map[string]struct{})
	pinned := []Choice{
		{Code: "system", Label: "System", Search: "System system locale"},
		{Code: "en", Label: "English", Search: "English English en"},
		{Code: "ru", Label: "Russian", Search: "Russian Русский ru"},
	}
	var rest []Choice
	for _, base := range display.Supported.BaseLanguages() {
		code := base.String()
		name := english.Name(base)
		if code == "" || name == "" {
			continue
		}
		result[code] = struct{}{}
		if code == "en" || code == "ru" {
			continue
		}
		nativeName := display.Languages(language.Make(code)).Name(base)
		label := name
		if nativeName != "" && nativeName != name {
			label += " — " + nativeName
		}
		label += " (" + code + ")"
		rest = append(rest, Choice{Code: code, Label: label, Search: name + " " + nativeName + " " + code})
	}
	for i := 1; i < len(pinned); i++ {
		result[pinned[i].Code] = struct{}{}
	}
	sort.Slice(rest, func(i, j int) bool {
		left, _, _ := strings.Cut(rest[i].Label, " —")
		right, _, _ := strings.Cut(rest[j].Label, " —")
		if left != right {
			return left < right
		}
		return rest[i].Code < rest[j].Code
	})
	return result, append(pinned, rest...)
}

// Choices returns the pinned choices followed by the English-name-sorted catalog.
func Choices() []Choice { return append([]Choice(nil), catalogChoices...) }

// Validate checks a canonical supported language code or the explicit system policy.
func Validate(code string) error {
	if code == "system" {
		return nil
	}
	if code != strings.ToLower(code) || len(code) < 2 || len(code) > 3 {
		return fmt.Errorf("unsupported content language %q", code)
	}
	if _, ok := supported[code]; !ok {
		return fmt.Errorf("unsupported content language %q", code)
	}
	return nil
}

// Load reads the saved preference; invalid values use English and return actionable feedback.
func Load(values preferences.Values) (string, error) {
	settings, err := values.Read()
	if err != nil {
		return Default, fmt.Errorf("cannot read content language preference: %w", err)
	}
	raw, ok := settings[key]
	if !ok {
		return Default, nil
	}
	var code string
	if err := json.Unmarshal(raw, &code); err != nil {
		return Default, fmt.Errorf("saved content language is invalid; choose a supported language: %w", err)
	}
	if err := Validate(code); err != nil {
		return Default, fmt.Errorf("saved content language is invalid; choose a supported language: %w", err)
	}
	return code, nil
}

// Save changes only the content-language key in the shared preferences transaction.
func Save(values preferences.Values, code string) error {
	if err := Validate(code); err != nil {
		return err
	}
	current, err := values.Read()
	if err != nil {
		return err
	}
	if raw, ok := current[key]; ok {
		var currentCode string
		if json.Unmarshal(raw, &currentCode) == nil && Validate(currentCode) == nil && currentCode == code {
			return nil
		}
	} else if code == Default {
		return nil
	}
	return values.Update(func(settings map[string]json.RawMessage) error {
		encoded, _ := json.Marshal(code)
		settings[key] = encoded
		return nil
	})
}

// Snapshot describes the confirmed preference and immutable startup policy.
type Snapshot struct {
	Committed       string `json:"committed"`
	Effective       string `json:"effective"`
	Error           string `json:"error"`
	Busy            bool   `json:"busy"`
	RestartRequired bool   `json:"restart_required"`
	Invalid         bool   `json:"invalid"`
}

// Controller serializes explicit saves while keeping the startup policy fixed.
type Controller struct {
	mu        sync.Mutex
	saveMu    sync.Mutex
	values    preferences.Values
	committed string
	effective string
	errText   string
	invalid   bool
	busy      bool
}

func New(values preferences.Values) *Controller {
	committed, err := Load(values)
	return &Controller{
		values: values, committed: committed, effective: committed, errText: errorText(err), invalid: err != nil,
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Snapshot{
		Committed: c.committed, Effective: c.effective, Error: c.errText, Busy: c.busy,
		RestartRequired: c.committed != c.effective, Invalid: c.invalid,
	}
}

// Save commits explicit user intent. Failed writes leave the confirmed value unchanged.
func (c *Controller) Save(code string) error {
	if err := Validate(code); err != nil {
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
	err := Save(c.values, code)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy = false
	if err != nil {
		c.errText = fmt.Sprintf("Could not save content language: %v", err)
		return err
	}
	c.committed = code
	c.invalid = false
	return nil
}
