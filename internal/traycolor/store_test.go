package traycolor

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"runix/internal/datadb"

	"github.com/stretchr/testify/suite"
)

type storeSuite struct {
	suite.Suite
	data *datadb.Store
	home string
}

func TestStoreSuite(t *testing.T) { suite.Run(t, new(storeSuite)) }

func (s *storeSuite) SetupTest() {
	s.home = s.T().TempDir()
	data, err := datadb.Open(s.T().Context(), datadb.Environment{DataHome: filepath.Join(s.home, "data"), Home: s.home})
	s.Require().NoError(err)
	s.data = data
}

func (s *storeSuite) TearDownTest() {
	s.Require().NoError(s.data.Close(context.Background()))
}

func (s *storeSuite) TestDefaultSaveAndReopen() {
	ctx := s.T().Context()
	store := NewStore(s.data)
	mode, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(ColoredDark, mode)
	var rows int
	s.Require().NoError(s.data.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM tray_color_preference").Scan(&rows)
	}))
	s.Zero(rows, "loading the default must not persist a choice")
	s.Require().NoError(store.Save(ctx, MonochromeLight))
	s.Require().NoError(s.data.Close(ctx))
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(s.home, "data"), Home: s.home})
	s.Require().NoError(err)
	s.data = data
	mode, err = NewStore(data).Load(ctx)
	s.Require().NoError(err)
	s.Equal(MonochromeLight, mode)
}

func (s *storeSuite) TestInvalidSavedModeFailsWithoutOverwrite() {
	ctx := s.T().Context()
	s.Require().NoError(s.data.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO tray_color_preference(id,mode) VALUES(1,'unknown')")
		return err
	}))
	mode, err := NewStore(s.data).Load(ctx)
	s.ErrorContains(err, "choose a valid tray color mode")
	s.Empty(mode)
	var persisted string
	s.Require().NoError(s.data.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT mode FROM tray_color_preference WHERE id=1").Scan(&persisted)
	}))
	s.Equal("unknown", persisted)
}

func (s *storeSuite) TestSaveRejectsInvalidMode() {
	err := NewStore(s.data).Save(s.T().Context(), Mode("bogus"))
	s.ErrorContains(err, "invalid tray color mode")
}
