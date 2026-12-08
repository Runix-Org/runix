package waylandhotkey

/*
#cgo pkg-config: xkbcommon
#include <xkbcommon/xkbcommon.h>
static uint32_t runix_keysym_unicode(uint32_t key) { return xkb_keysym_to_utf32(key); }
static int runix_keysym_name(uint32_t key, char *name) { return xkb_keysym_get_name(key,name,128); }
*/
import "C"

import (
	"fmt"
	"strings"
	"unicode"
)

const (
	Shift uint32 = 1 << iota
	Ctrl
	Alt
	Super
)

const modifierMask = Shift | Ctrl | Alt | Super

// Combination identifies an unshifted XKB keysym and protocol modifiers.
type Combination struct {
	Keysym    uint32 `json:"keysym"`
	Modifiers uint32 `json:"modifiers"`
}

type TriggerKind string

const (
	TriggerKeyboard TriggerKind = "keyboard"
	TriggerButton   TriggerKind = "button"
)

// Trigger identifies a keyboard combination or a pointer button.
type Trigger struct {
	Kind     TriggerKind `json:"kind"`
	Keyboard Combination `json:"keyboard,omitempty"`
	Button   uint32      `json:"button,omitempty"`
}

// UnsupportedError marks a valid trigger that this backend cannot serialize.
type UnsupportedError struct{ Trigger Trigger }

func (e *UnsupportedError) Error() string {
	return "unsupported trigger for XDG shortcut serialization"
}

// ValidateWire checks the discriminated trigger representation.
func (t Trigger) ValidateWire() error {
	switch t.Kind {
	case TriggerKeyboard:
		if t.Button != 0 {
			return fmt.Errorf("keyboard trigger has a button")
		}
		return t.Keyboard.ValidateWire()
	case TriggerButton:
		if t.Button == 0 {
			return fmt.Errorf("button trigger requires a button number")
		}
		if t.Keyboard != (Combination{}) {
			return fmt.Errorf("button trigger has a keyboard combination")
		}
		return nil
	default:
		return fmt.Errorf("unsupported trigger kind")
	}
}

// Normalized validates the trigger wire shape and canonicalizes keyboard keysyms.
func (t Trigger) Normalized() (Trigger, error) {
	if err := t.ValidateWire(); err != nil {
		return Trigger{}, err
	}
	if t.Kind == TriggerKeyboard {
		t.Keyboard.Keysym = uint32(C.xkb_keysym_to_lower(C.uint(t.Keyboard.Keysym)))
	}
	return t, nil
}

// Equal reports whether two valid triggers identify the same combination.
func (t Trigger) Equal(other Trigger) bool {
	normalized, err := t.Normalized()
	if err != nil {
		return false
	}
	otherNormalized, err := other.Normalized()
	if err != nil {
		return false
	}
	return normalized.Kind == otherNormalized.Kind && normalized.Keyboard == otherNormalized.Keyboard &&
		normalized.Button == otherNormalized.Button
}

// Validate checks whether the product supports the trigger.
func (t Trigger) Validate() error {
	switch t.Kind {
	case TriggerKeyboard:
		if t.Button != 0 {
			return fmt.Errorf("keyboard trigger has a button")
		}
		return t.Keyboard.Validate()
	case TriggerButton:
		if err := t.ValidateWire(); err != nil {
			return err
		}
		return &UnsupportedError{Trigger: t}
	default:
		return t.ValidateWire()
	}
}

// XDG returns the XDG Desktop Portal accelerator representation.
func (t Trigger) XDG() (string, error) {
	if err := t.Validate(); err != nil {
		return "", err
	}
	c := t.Keyboard
	name := xkbName(c.Keysym)
	if name == "" {
		return "", fmt.Errorf("unsupported key symbol")
	}
	if !validXDGKeyName(name) {
		return "", fmt.Errorf("unsupported XKB key name")
	}
	parts := make([]string, 0, 5)
	if c.Modifiers&Ctrl != 0 {
		parts = append(parts, "CTRL")
	}
	if c.Modifiers&Shift != 0 {
		parts = append(parts, "SHIFT")
	}
	if c.Modifiers&Alt != 0 {
		parts = append(parts, "ALT")
	}
	if c.Modifiers&Super != 0 {
		parts = append(parts, "LOGO")
	}
	parts = append(parts, name)
	return strings.Join(parts, "+"), nil
}

func validXDGKeyName(name string) bool {
	if name == "" || strings.HasPrefix(name, "0x") {
		return false
	}
	for _, char := range name {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') &&
			(char < '0' || char > '9') && char != '_' {
			return false
		}
	}
	return true
}

func (t Trigger) Label() string {
	if t.Kind == TriggerButton {
		return fmt.Sprintf("Button %d", t.Button)
	}
	return t.Keyboard.Label()
}

func (c Combination) ValidateWire() error {
	if c.Modifiers & ^modifierMask != 0 {
		return fmt.Errorf("unsupported modifier")
	}
	if c.Keysym == 0 || xkbName(c.Keysym) == "" {
		return fmt.Errorf("unsupported key symbol")
	}
	return nil
}

func (c Combination) Validate() error {
	if c.Modifiers & ^modifierMask != 0 {
		return fmt.Errorf("unsupported modifier")
	}
	name := xkbName(c.Keysym)
	if c.Keysym == 0 || name == "" {
		return fmt.Errorf("unsupported key symbol")
	}
	if _, ok := specialNames[c.Keysym]; ok {
		return nil
	}
	if strings.Contains(name, "Lock") || strings.HasSuffix(name, "Shift") ||
		strings.HasSuffix(name, "Control") || strings.HasSuffix(name, "Alt") ||
		strings.HasSuffix(name, "Super") || strings.HasSuffix(name, "Meta") ||
		strings.HasSuffix(name, "Hyper") || name == "Escape" || name == "Mode_switch" {
		return fmt.Errorf("choose a regular key, not %s", name)
	}
	if unicode.IsPrint(rune(C.runix_keysym_unicode(C.uint(c.Keysym)))) {
		return nil
	}
	return fmt.Errorf("unsupported key symbol")
}

func xkbName(sym uint32) string {
	var buf [128]C.char
	if C.runix_keysym_name(C.uint(sym), &buf[0]) < 0 {
		return ""
	}
	return C.GoString(&buf[0])
}

func (c Combination) Label() string { return Format(c) }

func Format(c Combination) string {
	parts := make([]string, 0, 5)
	if c.Modifiers&Super != 0 {
		parts = append(parts, "Super")
	}
	if c.Modifiers&Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if c.Modifiers&Alt != 0 {
		parts = append(parts, "Alt")
	}
	if c.Modifiers&Shift != 0 {
		parts = append(parts, "Shift")
	}
	key := keyName(c.Keysym)
	if key == "" {
		return "Unsupported key"
	}
	parts = append(parts, key)
	return strings.Join(parts, " + ")
}

var specialNames = map[uint32]string{
	0xff08: "Backspace", 0xff09: "Tab", 0xff0d: "Enter", 0xff13: "Pause",
	0xff50: "Home", 0xff51: "Left", 0xff52: "Up", 0xff53: "Right", 0xff54: "Down",
	0xff55: "Page Up", 0xff56: "Page Down", 0xff57: "End", 0xff63: "Insert",
	0xffbe: "F1", 0xffbf: "F2", 0xffc0: "F3", 0xffc1: "F4", 0xffc2: "F5",
	0xffc3: "F6", 0xffc4: "F7", 0xffc5: "F8", 0xffc6: "F9", 0xffc7: "F10",
	0xffc8: "F11", 0xffc9: "F12", 0xffca: "F13", 0xffcb: "F14", 0xffcc: "F15",
	0xffcd: "F16", 0xffce: "F17", 0xffcf: "F18", 0xffd0: "F19", 0xffd1: "F20",
	0xffd2: "F21", 0xffd3: "F22", 0xffd4: "F23", 0xffd5: "F24", 0xffd6: "F25",
	0xffd7: "F26", 0xffd8: "F27", 0xffd9: "F28", 0xffda: "F29", 0xffdb: "F30",
	0xffdc: "F31", 0xffdd: "F32", 0xffde: "F33", 0xffdf: "F34", 0xffe0: "F35",
	0xffbd: "Keypad =", 0xffaa: "Keypad *", 0xffab: "Keypad +", 0xffac: "Keypad ,",
	0xffad: "Keypad -", 0xffae: "Keypad .", 0xffaf: "Keypad /", 0xffb0: "Keypad 0",
	0xffb1: "Keypad 1", 0xffb2: "Keypad 2", 0xffb3: "Keypad 3", 0xffb4: "Keypad 4",
	0xffb5: "Keypad 5", 0xffb6: "Keypad 6", 0xffb7: "Keypad 7", 0xffb8: "Keypad 8",
	0xffb9: "Keypad 9", 0xff8d: "Keypad Enter", 0xff95: "Keypad Home",
	0xff96: "Keypad Left", 0xff97: "Keypad Up", 0xff98: "Keypad Right", 0xff99: "Keypad Down",
	0xff9a: "Keypad Page Up", 0xff9b: "Keypad Page Down", 0xff9c: "Keypad End",
	0xff9d: "Keypad Begin", 0xff9e: "Keypad Insert", 0xff9f: "Keypad Delete",
	0x1008ff12: "Audio Mute", 0x1008ff11: "Volume Down", 0x1008ff13: "Volume Up",
	0x1008ff14: "Play", 0x1008ff15: "Stop", 0x1008ff16: "Previous Track", 0x1008ff17: "Next Track",
	0x1008ff2f: "Browser Home", 0x1008ff26: "Browser Back", 0x1008ff27: "Browser Forward", 0x1008ff18: "Mail",
}

func keyName(sym uint32) string {
	if name, ok := specialNames[sym]; ok {
		return name
	}
	u := rune(C.runix_keysym_unicode(C.uint(sym)))
	if !unicode.IsPrint(u) {
		return ""
	}
	u = unicode.ToUpper(u)
	return string(u)
}
