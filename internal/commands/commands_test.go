package commands

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type commandSuite struct{ suite.Suite }

func TestCommandSuite(t *testing.T) { suite.Run(t, new(commandSuite)) }

func (s *commandSuite) TestFullRoutes() {
	for _, test := range []struct {
		name      string
		full      FullCommand
		operation string
	}{
		{"toggle", FullCommand{}, "toggle"},
		{"settings", FullCommand{Page: "settings"}, "settings"},
		{"appearance", FullCommand{Page: "settings", Section: "appearance"}, "settings:appearance"},
		{"shortcut", FullCommand{Page: "settings", Section: "shortcut"}, "settings:general#toggle-shortcut"},
		{
			"content-language",
			FullCommand{Page: "settings", Anchor: "content-language"},
			"settings:general#content-language",
		},
		{
			"scale-anchor",
			FullCommand{Page: "settings", Section: "appearance", Anchor: "interface-scale"},
			"settings:appearance#interface-scale",
		},
	} {
		s.Run(test.name, func() {
			operation, err := Resolve(test.full.Request())
			s.Require().NoError(err)
			s.Equal(test.operation, operation)
		})
	}
}

func (s *commandSuite) TestInvalidFullOptions() {
	for _, args := range [][]string{
		{"--help"},
		{"-h"},
		{"--unknown"},
		{"unexpected"},
		{"--", "--page", "settings"},
		{"--page"},
		{"--page", "bogus"},
		{"--section"},
		{"--section", "appearance"},
		{"--page", "settings", "--section", "unknown"},
		{"--anchor", "content-language"},
		{"--page", "settings", "--anchor", "unknown"},
		{"--page", "settings", "--section", "appearance", "--anchor", "content-language"},
	} {
		s.Run(strings.Join(args, "_"), func() {
			_, err := Resolve(Request{Kind: "cmd", Name: "full", Args: args})
			s.Error(err)
		})
	}
}

func (s *commandSuite) TestRepeatedSectionUsesLastChoice() {
	operation, err := Resolve(Request{Kind: "cmd", Name: "full", Args: []string{
		"--page", "settings", "--section", "appearance", "--section", "shortcut",
	}})
	s.Require().NoError(err)
	s.Equal("settings:general#toggle-shortcut", operation)
}

func (s *commandSuite) TestNoopControlDoesNotSelectVisibilityAction() {
	operation, err := Resolve(Request{Kind: "control", Name: "noop"})
	s.Require().NoError(err)
	s.Equal("noop", operation)
	_, err = Resolve(Request{Kind: "control", Name: "noop", Args: []string{"unexpected"}})
	s.Error(err)
}
