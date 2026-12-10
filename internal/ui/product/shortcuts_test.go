package product

import (
	"context"
	"testing"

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

func (s *recorderSuite) TestCandidateNeedsFullReleaseAndExplicitConfirmation() {
	var draft recorderDraft
	draft.reset(true)
	draft.release(true)
	s.True(draft.opening)
	s.False(draft.ready(draft.token, false))
	draft.release(false)
	s.False(draft.opening)
	s.False(draft.ready(draft.token, false), "opening the recorder must not save the old assignment")
	draft.candidate(waylandhotkey.Combination{Keysym: 'p', Modifiers: waylandhotkey.Super})
	token := draft.token
	draft.release(true)
	s.False(draft.ready(token, true))
	draft.release(false)
	s.True(draft.ready(token, false), "a fully released candidate is ready but is not saved until confirmed")
	draft.reset(false)
	s.False(draft.ready(token, false), "cancel invalidates the candidate")
}

func (s *recorderSuite) TestSupersededPreviewCannotConfirmAndCancelsOutstandingWork() {
	target := hotkeysettings.Assignment{Action: "toggle"}
	combination := waylandhotkey.Combination{Keysym: 'p', Modifiers: waylandhotkey.Super}
	adapter := &shortcutAdapter{
		draft: recorderDraft{token: 7, combination: combination, valid: true},
		value: hotkeysettings.UISnapshot{Capabilities: hotkeysettings.Capabilities{
			Ownership: hotkeysettings.ApplicationManaged,
		}},
		recording: true, captureActive: true, recordTarget: target,
		commands: make(chan shortcutCommand, 1), lifetimeContext: context.Background(),
	}
	adapter.previewCandidate()
	first := <-adapter.commands
	s.NoError(first.ctx.Err())
	s.False(adapter.confirmRecording(), "a pending registration cannot be confirmed")
	adapter.commands <- shortcutCommand{command: hotkeysettings.UICommand{Action: "refresh"}}
	adapter.draft.candidate(waylandhotkey.Combination{Keysym: 'q', Modifiers: waylandhotkey.Super})
	adapter.previewCandidate()
	s.ErrorIs(first.ctx.Err(), context.Canceled)
	second := adapter.queuedPreview
	s.NoError(second.ctx.Err())
	s.False(adapter.confirmRecording(), "the replacement must also wait for acceptance")
	adapter.discardPreview()
	s.ErrorIs(second.ctx.Err(), context.Canceled)
	s.False(adapter.previewReady)
	<-adapter.commands
	adapter.flushPreview()
	cleanup := <-adapter.commands
	s.Equal("discard-preview", cleanup.command.Action,
		"the last queued intent releases the resource rather than registering the abandoned chord")
	s.Equal(second.command.PreviewToken, cleanup.command.PreviewToken)
}
