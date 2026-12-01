package usage

import (
	"context"
)

func (s *StoreSuite) TestBrowserFailedWritesKeepCommittedPreference() {
	ctx := context.Background()
	store := s.open(s.env())
	s.Require().NoError(store.SaveDefaultBrowser(ctx, "original.desktop"))
	for _, id := range []string{" ", " leading.desktop", "bad\n.desktop", "bad\u2028.desktop", "\xff"} {
		s.Error(store.SaveDefaultBrowser(ctx, id))
	}
	s.exec(store.db, "PRAGMA query_only=ON")
	s.Error(store.SaveDefaultBrowser(ctx, "replacement.desktop"))
	s.Error(store.SaveDefaultBrowser(ctx, ""))
	s.exec(store.db, "PRAGMA query_only=OFF")
	id, err := store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("original.desktop", id)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	s.ErrorIs(store.SaveDefaultBrowser(canceled, "canceled.desktop"), context.Canceled)
	s.Require().NoError(store.Close(ctx))
	s.ErrorIs(store.SaveDefaultBrowser(ctx, "closed.desktop"), ErrClosed)
	_, err = store.LoadDefaultBrowser(ctx)
	s.ErrorIs(err, ErrClosed)
}
