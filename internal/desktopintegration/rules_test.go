package desktopintegration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type rulesSuite struct{ suite.Suite }

func TestRulesSuite(t *testing.T) { suite.Run(t, new(rulesSuite)) }

func (s *rulesSuite) TestReloadRestoresRulesAndShutdownDisablesThem() {
	client, server := net.Pipe()
	defer server.Close()
	var enabled atomic.Bool
	var reject atomic.Bool
	applied := make(chan struct{}, 8)
	failures := make(chan error, 8)
	stop, err := watchWindowRules(context.Background(), client, func(ctx context.Context, value bool) error {
		if _, bounded := ctx.Deadline(); !bounded {
			return errors.New("missing request deadline")
		}
		if reject.Load() {
			return errors.New("compositor rejected window rules")
		}
		enabled.Store(value)
		applied <- struct{}{}
		return nil
	}, func(err error) { failures <- err })
	s.Require().NoError(err)
	defer stop()
	s.Require().True(enabled.Load(), "rules must be installed before startup returns")
	<-applied
	// A reload discards runtime configuration; unrelated events must not restore it.
	enabled.Store(false)
	reject.Store(true)
	_, err = fmt.Fprint(server, "activewindow>>other,title\nconfigreloaded>>\n")
	s.Require().NoError(err)
	select {
	case err = <-failures:
		s.Contains(err.Error(), "rejected")
	case <-time.After(time.Second):
		s.Require().FailNow("reload failure was not reported")
	}
	s.False(enabled.Load())
	reject.Store(false)
	_, err = fmt.Fprint(server, "configreloaded>>\n")
	s.Require().NoError(err)
	select {
	case <-applied:
	case <-time.After(time.Second):
		s.Require().FailNow("rules were not restored on the next reload")
	}
	s.True(enabled.Load())
	stop()
	s.False(enabled.Load(), "Quit must disable the session rule")
	<-applied
	stop()
	s.Empty(applied, "repeated shutdown must not change compositor state again")
	s.Empty(failures, "shutdown must not report the intentional connection close")
}

func (s *rulesSuite) TestStartupFailureClosesSubscription() {
	client, server := net.Pipe()
	defer server.Close()
	s.Require().NoError(server.SetReadDeadline(time.Now().Add(time.Second)))
	stop, err := watchWindowRules(context.Background(), client, func(context.Context, bool) error {
		return errors.New("permission refused by compositor")
	}, func(err error) { s.Fail("unexpected asynchronous error", err.Error()) })
	s.Require().ErrorContains(err, "permission refused")
	s.Nil(stop)
	_, err = server.Read(make([]byte, 1))
	s.ErrorIs(err, io.EOF, "startup failure must close the otherwise idle subscription")
}

func (s *rulesSuite) TestLostSubscriptionReportsRecoveryAction() {
	client, server := net.Pipe()
	failures := make(chan error, 1)
	stop, err := watchWindowRules(context.Background(), client, func(context.Context, bool) error {
		return nil
	}, func(err error) { failures <- err })
	s.Require().NoError(err)
	defer stop()
	s.Require().NoError(server.Close())
	select {
	case err = <-failures:
		s.Contains(err.Error(), "restart runix")
	case <-time.After(time.Second):
		s.Require().FailNow("lost event subscription was not reported")
	}
}

func (s *rulesSuite) TestRulesMatchBothWindowTitles() {
	directory := s.T().TempDir()
	helper := filepath.Join(directory, "hyprctl")
	capture := filepath.Join(directory, "rules")
	script := "#!/bin/sh\nprintf '%s' \"$2\" > \"$RULES_CAPTURE\"\nprintf ok\n"
	s.Require().NoError(os.WriteFile(helper, []byte(script), 0o600))
	s.Require().NoError(os.Chmod(helper, 0o700))
	s.T().Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	s.T().Setenv("RULES_CAPTURE", capture)
	s.Require().NoError(setWindowRules(context.Background(), true))
	code, err := os.ReadFile(capture)
	s.Require().NoError(err)
	s.Contains(string(code), `match={class="^runix$",title="^runix$"}`)
	s.Contains(string(code), `match={class="^runix$",title="^runix Settings$"}`)
}
