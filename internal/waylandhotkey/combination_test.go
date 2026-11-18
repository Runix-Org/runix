package waylandhotkey

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/suite"
)

type combinationSuite struct{ suite.Suite }

func TestCombinationSuite(t *testing.T) { suite.Run(t, new(combinationSuite)) }

func (s *combinationSuite) TestReadableSymbolLabels() {
	cases := []struct {
		combination Combination
		want        string
	}{
		{Combination{Keysym: 'p', Modifiers: Super}, "Super + P"},
		{Combination{Keysym: 0xffc5}, "F8"},
		{Combination{Keysym: 0xffb4, Modifiers: Ctrl}, "Ctrl + Keypad 4"},
		{Combination{Keysym: 0x6cc, Modifiers: Alt}, "Alt + Л"},
		{Combination{Keysym: '?', Modifiers: Shift | Super}, "Super + Shift + ?"},
		{Combination{Keysym: 0x1008ff12}, "Audio Mute"},
	}
	for _, tc := range cases {
		s.Run(fmt.Sprintf("%x", tc.combination.Keysym), func() {
			s.Equal(tc.want, Format(tc.combination))
		})
	}
}

func (s *combinationSuite) TestRejectUnknownModifierAndLockSymbols() {
	for _, keysym := range []uint32{0, 0xdead, 0xff1b, 0xffe1, 0xffe5, 0xff7f, 0xff14} {
		s.Run(fmt.Sprintf("%x", keysym), func() {
			s.Error((Combination{Keysym: keysym, Modifiers: Super}).Validate())
		})
	}
	s.Error((Combination{Keysym: 'p', Modifiers: 16}).Validate())
}
