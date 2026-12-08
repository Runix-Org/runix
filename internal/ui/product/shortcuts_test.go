package product

import (
	"testing"
	"time"

	"runix/internal/hotkeysettings"
	"runix/internal/waylandhotkey"

	qt "github.com/mappu/miqt/qt6"
	"github.com/stretchr/testify/suite"
)

type recorderSuite struct{ suite.Suite }

func TestRecorderSuite(t *testing.T) { suite.Run(t, new(recorderSuite)) }

func (s *recorderSuite) TestChoicesExposeEffectiveLabelOnlyForConfirmedChosenTrigger() {
	target := hotkeysettings.Assignment{Action: "toggle", Enabled: true}
	chosen := waylandhotkey.Trigger{
		Kind:     waylandhotkey.TriggerKeyboard,
		Keyboard: waylandhotkey.Combination{Keysym: 'P', Modifiers: waylandhotkey.Super},
	}
	effective := waylandhotkey.Trigger{
		Kind:     waylandhotkey.TriggerKeyboard,
		Keyboard: waylandhotkey.Combination{Keysym: 'p', Modifiers: waylandhotkey.Super},
	}
	adapter := &shortcutAdapter{value: hotkeysettings.UISnapshot{
		Assignments: []hotkeysettings.Assignment{target},
		Targets: []hotkeysettings.TargetStatus{{
			Target: target, State: hotkeysettings.ResultActive,
			Preferred: &chosen, Effective: &effective,
		}},
	}}
	choice := adapter.choices()[0]
	s.Equal(effective.Label(), choice.EffectiveLabel)

	adapter.value.Targets[0].State = hotkeysettings.ResultMismatch
	choice = adapter.choices()[0]
	s.Empty(choice.EffectiveLabel)
	s.Equal(hotkeysettings.ResultMismatch, choice.State)

	adapter.value.Targets[0].State = hotkeysettings.ResultUnconfirmed
	choice = adapter.choices()[0]
	s.Empty(choice.EffectiveLabel)
	s.Equal(hotkeysettings.ResultUnconfirmed, choice.State)

	adapter.value.Targets[0].State = hotkeysettings.ResultActive
	adapter.value.Targets[0].Effective = &waylandhotkey.Trigger{
		Kind:     waylandhotkey.TriggerKeyboard,
		Keyboard: waylandhotkey.Combination{Keysym: 'q', Modifiers: waylandhotkey.Super},
	}
	s.Empty(adapter.choices()[0].EffectiveLabel)
}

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

func (s *recorderSuite) TestCountdownRequiresFullReleaseAndCurrentToken() {
	now := time.Unix(100, 0)
	var draft recorderDraft
	draft.reset(true)
	draft.release(now, true)
	s.True(draft.opening)
	s.False(draft.ready(draft.token, false))
	draft.release(now, false)
	s.False(draft.opening)
	s.False(draft.ready(draft.token, false), "opening the recorder must not save the old assignment")
	draft.candidate(waylandhotkey.Combination{Keysym: 'p', Modifiers: waylandhotkey.Super})
	oldToken := draft.token
	draft.release(now, true)
	s.False(draft.due(now.Add(2*time.Second), oldToken, true))
	draft.release(now, false)
	s.True(draft.ready(oldToken, false), "Enter may confirm a fully released chord")
	s.False(draft.due(now.Add(recorderDelay-time.Millisecond), oldToken, false))
	s.True(draft.due(now.Add(recorderDelay), oldToken, false))
	draft.reset(false)
	s.False(draft.due(now.Add(2*time.Second), oldToken, false))
	draft.candidate(waylandhotkey.Combination{Keysym: 'q', Modifiers: waylandhotkey.Ctrl})
	draft.release(now.Add(time.Second), false)
	s.False(draft.due(now.Add(3*time.Second), oldToken, false), "a stale timer cannot save a replacement")
	s.False(draft.due(now.Add(2*time.Second), draft.token, false))
	s.True(draft.due(now.Add(3*time.Second), draft.token, false))
	draft.reset(false)
	s.False(draft.ready(draft.token, false), "cancel and invalid input erase the pending save")
}
