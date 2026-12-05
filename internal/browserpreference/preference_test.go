package browserpreference

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/usage"
)

type PreferenceSuite struct{ suite.Suite }

func TestPreferenceSuite(t *testing.T) { suite.Run(t, new(PreferenceSuite)) }

func (s *PreferenceSuite) TestFailedAndPendingWritesKeepCommittedChoice() {
	ctx := context.Background()
	env := usage.Environment{StateHome: s.T().TempDir()}
	dataEnv := datadb.Environment{DataHome: s.T().TempDir()}
	data, err := datadb.Open(ctx, dataEnv)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(ctx)) })
	store, err := usage.OpenPreferences(ctx, data, env)
	s.Require().NoError(err)
	p, err := Open(ctx, store)
	s.Require().NoError(err)
	s.Require().NoError(p.Save(ctx, "kept.desktop"))
	db, err := sql.Open("sqlite", filepath.Join(dataEnv.DataHome, "runix/db.sqlite"))
	s.Require().NoError(err)
	defer db.Close()
	_, err = db.ExecContext(ctx, "BEGIN IMMEDIATE")
	s.Require().NoError(err)
	done := make(chan error, 1)
	go func() {
		writeCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		done <- p.Save(writeCtx, "replacement.desktop")
	}()
	s.Equal("kept.desktop", p.ID())
	s.Error(<-done)
	s.Equal("kept.desktop", p.ID())
	_, err = db.ExecContext(ctx, "ROLLBACK")
	s.Require().NoError(err)
	s.Require().NoError(p.Save(ctx, ""))
	s.Empty(p.ID())
	reopened, err := Open(ctx, store)
	s.Require().NoError(err)
	s.Empty(reopened.ID())
}
