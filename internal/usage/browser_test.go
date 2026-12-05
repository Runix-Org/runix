package usage

import (
	"context"
	"database/sql"

	"runix/internal/datadb"
)

func (s *StoreSuite) TestBrowserFailedWritesKeepCommittedPreference() {
	ctx := context.Background()
	preferences := s.openPreferences(s.env())
	s.Require().NoError(preferences.SaveDefaultBrowser(ctx, "original.desktop"))
	for _, id := range []string{" ", " leading.desktop", "bad\n.desktop", "bad\u2028.desktop", "\xff"} {
		s.Error(preferences.SaveDefaultBrowser(ctx, id))
	}
	s.Require().NoError(preferences.data.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TRIGGER reject_browser BEFORE UPDATE ON browser_preference
			BEGIN SELECT RAISE(ABORT, 'rejected'); END`)
		return err
	}))
	s.Error(preferences.SaveDefaultBrowser(ctx, "replacement.desktop"))
	id, err := preferences.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("original.desktop", id)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.ErrorIs(preferences.SaveDefaultBrowser(canceled, "canceled.desktop"), context.Canceled)
	s.Require().NoError(preferences.data.Close(ctx))
	s.ErrorIs(preferences.SaveDefaultBrowser(ctx, "closed.desktop"), datadb.ErrClosed)
	_, err = preferences.LoadDefaultBrowser(ctx)
	s.ErrorIs(err, datadb.ErrClosed)
}
