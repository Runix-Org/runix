package waylandhotkey

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
)

type triggerSuite struct{ suite.Suite }

func TestTriggerSuite(t *testing.T) { suite.Run(t, new(triggerSuite)) }

func (s *triggerSuite) TestNormalizedCanonicalizesKeysymAndEqualIgnoresLabels() {
	upper := Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'P', Modifiers: Ctrl}}
	lower := Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'p', Modifiers: Ctrl}}
	normalized, err := upper.Normalized()
	s.Require().NoError(err)
	s.Equal(uint32('p'), normalized.Keyboard.Keysym)
	s.True(upper.Equal(lower))
	s.False(upper.Equal(Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'p'}}))
	s.False(upper.Equal(Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'q', Modifiers: Ctrl}}))
	s.False(upper.Equal(Trigger{Kind: TriggerButton, Button: 1}))
}

func (s *triggerSuite) TestNormalizedRejectsInvalidWireShapes() {
	for _, trigger := range []Trigger{
		{},
		{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'a'}, Button: 1},
		{Kind: TriggerKeyboard, Keyboard: Combination{}},
		{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'a', Modifiers: modifierMask + 1}},
		{Kind: TriggerButton},
	} {
		normalized, err := trigger.Normalized()
		s.Error(err)
		s.Equal(Trigger{}, normalized)
		s.False(trigger.Equal(trigger))
	}
}

func (s *triggerSuite) TestXDGAcceleratorsUseCanonicalXKBNames() {
	cases := []struct {
		trigger Trigger
		want    string
	}{
		{
			Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'p', Modifiers: Ctrl | Shift | Alt | Super}},
			"CTRL+SHIFT+ALT+LOGO+p",
		},
		{Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 0xffc5, Modifiers: Super}}, "LOGO+F8"},
		{Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 0x6cc, Modifiers: Ctrl}}, "CTRL+Cyrillic_el"},
		{Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'a'}}, "a"},
		{Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: '?'}}, "question"},
		{Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 0xff0d}}, "Return"},
	}
	for _, tc := range cases {
		s.Equal(tc.want, mustXDG(s, tc.trigger))
	}
}

func (s *triggerSuite) TestXDGKeyNameGrammarRejectsSyntheticNames() {
	for _, name := range []string{"0xdead", "a-b", "café", ""} {
		s.False(validXDGKeyName(name))
	}
	for _, name := range []string{"Return", "Cyrillic_el", "question", "XF86AudioMute"} {
		s.True(validXDGKeyName(name))
	}
}

func (s *triggerSuite) TestValidationRejectsInvalidKeyboardProductInput() {
	for _, keysym := range []uint32{0, 0xff1b, 0xdead} {
		trigger := Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: keysym, Modifiers: Super}}
		s.Error(trigger.Validate())
		_, err := trigger.XDG()
		s.Error(err)
		var unsupported *UnsupportedError
		s.False(errors.As(err, &unsupported))
	}
}

func (s *triggerSuite) TestWireAndProductValidationDifferForButtons() {
	escape := Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 0xff1b, Modifiers: Super}}
	s.NoError(escape.ValidateWire())
	s.Error(escape.Validate())
	button := Trigger{Kind: TriggerButton, Button: 1}
	s.NoError(button.ValidateWire())
	var unsupported *UnsupportedError
	s.ErrorAs(button.Validate(), &unsupported)
	_, err := button.XDG()
	s.ErrorAs(err, &unsupported)
	s.Error((Trigger{Kind: TriggerButton}).ValidateWire())
	s.Error((Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 'a'}, Button: 1}).ValidateWire())
}

func (s *triggerSuite) TestXDGRejectsInvalidKeyboardRatherThanGuessing() {
	_, err := (Trigger{Kind: TriggerKeyboard, Keyboard: Combination{Keysym: 0xff1b, Modifiers: Super}}).XDG()
	s.Error(err)
	s.False(errors.As(err, new(*UnsupportedError)))
}

func mustXDG(s *triggerSuite, trigger Trigger) string {
	value, err := trigger.XDG()
	s.Require().NoError(err)
	return value
}
