package product

import (
	"testing"

	qt "github.com/mappu/miqt/qt6"
	"github.com/stretchr/testify/suite"
)

type recorderSuite struct{ suite.Suite }

func TestRecorderSuite(t *testing.T) { suite.Run(t, new(recorderSuite)) }

func (s *recorderSuite) TestNativeUnshiftedSymbolIsPreserved() {
	modifiers := qt.ControlModifier | qt.AltModifier | qt.ShiftModifier | qt.MetaModifier
	latin, message := recordedCombination('p', qt.Key_P, modifiers)
	s.Empty(message)
	s.Equal(uint32('p'), latin.Keysym)
	s.Equal(uint32(15), latin.Modifiers)
	s.Equal("Super + Ctrl + Alt + Shift + P", latin.Label())
	cyrillic, message := recordedCombination(0x06d3, qt.Key(0x0441), qt.MetaModifier)
	s.Empty(message)
	s.NotEqual(latin.Keysym, cyrillic.Keysym)
	s.Equal("Super + С", cyrillic.Label())
	punctuation, message := recordedCombination(';', qt.Key_Colon, qt.ShiftModifier|qt.MetaModifier)
	s.Empty(message)
	s.Equal("Super + Shift + ;", punctuation.Label())
}

func (s *recorderSuite) TestModifierOnlyUnsupportedAndMissingNativeSymbol() {
	for _, key := range []qt.Key{qt.Key_Control, qt.Key_Shift, qt.Key_AltGr, qt.Key_Meta, qt.Key_CapsLock} {
		combination, message := recordedCombination('p', key, qt.ControlModifier)
		s.NotEmpty(message)
		s.Zero(combination)
	}
	_, message := recordedCombination('p', qt.Key_P, qt.GroupSwitchModifier)
	s.Contains(message, "not supported")
	_, message = recordedCombination(0, qt.Key_P, qt.NoModifier)
	s.NotEmpty(message)
	keypad, message := recordedCombination(0xffb1, qt.Key_1, qt.KeypadModifier)
	s.Empty(message)
	s.Equal("Keypad 1", keypad.Label())
	s.Zero(keypad.Modifiers)
}
