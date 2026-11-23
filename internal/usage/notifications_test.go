package usage

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/notifications"
)

type NotificationStoreSuite struct{ suite.Suite }

func TestNotificationStoreSuite(t *testing.T) { suite.Run(t, new(NotificationStoreSuite)) }

func (s *NotificationStoreSuite) open(env Environment) *Store {
	store, err := Open(context.Background(), env)
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(store.Close(context.Background())) })
	return store
}

func (s *NotificationStoreSuite) reserve(store *Store) uint64 {
	base, err := store.Reserve(context.Background())
	s.Require().NoError(err)
	return base
}

func notificationEntry(id uint64, severity notifications.Severity, now time.Time) notifications.PersistentEntry {
	e := notifications.PersistentEntry{
		ID: id, Source: "currency", Severity: severity, Title: "Updating exchange rates",
		Persistence: notifications.Persistent, Count: 1, CreatedAt: now, UpdatedAt: now,
	}
	if severity != notifications.Progress {
		e.CompletedAt = now
	}
	return e
}

func (s *NotificationStoreSuite) apply(
	store *Store, mutation notifications.Mutation, retention notifications.Retention,
) {
	s.Require().NoError(store.Apply(context.Background(), mutation, retention))
}

func (s *NotificationStoreSuite) load(store *Store, retention notifications.Retention) []notifications.PersistentEntry {
	entries, err := store.LoadNotifications(context.Background(), retention)
	s.Require().NoError(err)
	return entries
}

func (s *NotificationStoreSuite) TestPopulatedVersionThreeMigrationPreservesAllState() {
	ctx := context.Background()
	env := Environment{StateHome: s.T().TempDir()}
	path, err := env.Path()
	s.Require().NoError(err)
	s.Require().NoError(prepareFile(path))
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, createUsage+`; INSERT INTO launch_usage VALUES('desktop','kept',7);`+
		createWindowGeometry+`; INSERT INTO window_geometry VALUES(1,10,20,640,420,1);`+
		createBrowserPreference+`; INSERT INTO browser_preference VALUES(1,'browser.desktop'); PRAGMA user_version=3`)
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	store := s.open(env)
	counts, err := store.Load(ctx)
	s.Require().NoError(err)
	s.Equal(Statistics{Count: 7}, counts[launchable.Identity{ProviderID: "desktop", ItemID: "kept"}])
	geometry, err := store.LoadWindowGeometry(ctx)
	s.Require().NoError(err)
	s.Equal(&WindowGeometry{X: 10, Y: 20, Width: 640, Height: 420, Positioned: true}, geometry)
	browser, err := store.LoadDefaultBrowser(ctx)
	s.Require().NoError(err)
	s.Equal("browser.desktop", browser)
	s.Empty(s.load(store, notifications.Retention{}))
}

func (s *NotificationStoreSuite) TestLiveOwnersAndAbandonedProgressRecovery() {
	ctx := context.Background()
	env := Environment{StateHome: s.T().TempDir()}
	first := s.open(env)
	base := s.reserve(first)
	e := notificationEntry(base+1, notifications.Progress, time.Now())
	s.apply(first, notifications.Mutation{Upserts: []notifications.PersistentEntry{e}}, notifications.Retention{})
	second := s.open(env)
	s.Greater(s.reserve(second), base)
	live := s.load(second, notifications.Retention{})
	s.Require().Len(live, 1)
	s.Equal(notifications.Progress, live[0].Severity)
	s.True(live[0].CompletedAt.IsZero())
	// A different boot identity cannot own a live process, even if its PID was reused.
	abandoned := "previous-boot:1:0:abandoned-session"
	_, err := first.db.ExecContext(ctx, "INSERT INTO notification_owners VALUES(?,1)", abandoned)
	s.Require().NoError(err)
	_, err = first.db.ExecContext(ctx, "UPDATE notification_history SET owner=? WHERE id=?", abandoned, e.ID)
	s.Require().NoError(err)
	recovered := s.load(second, notifications.Retention{})
	s.Require().Len(recovered, 1)
	s.Equal(e.ID, recovered[0].ID)
	s.Equal(notifications.Info, recovered[0].Severity)
	s.Contains(recovered[0].Message, "Interrupted")
	s.False(recovered[0].CompletedAt.IsZero())
	completion := recovered[0].CompletedAt
	s.Equal(completion, s.load(second, notifications.Retention{})[0].CompletedAt)

	other := notificationEntry(base+2, notifications.Progress, time.Now())
	s.apply(first, notifications.Mutation{Upserts: []notifications.PersistentEntry{other}}, notifications.Retention{})
	s.Require().NoError(first.Close(ctx))
	for _, entry := range s.load(second, notifications.Retention{}) {
		s.NotEqual(notifications.Progress, entry.Severity)
	}
}

func (s *NotificationStoreSuite) TestRetentionUsesCompletionAndKeepsOneProgressRow() {
	store := s.open(Environment{StateHome: s.T().TempDir()})
	base := s.reserve(store)
	now := time.Now()
	retention := notifications.Retention{Now: now, Age: time.Hour, Limit: 2}
	active := notificationEntry(base+1, notifications.Progress, now.Add(-48*time.Hour))
	recent := notificationEntry(base+2, notifications.Success, now.Add(-48*time.Hour))
	recent.CompletedAt, recent.UpdatedAt = now.Add(-time.Minute), now.Add(-time.Minute)
	expired := notificationEntry(base+3, notifications.Error, now.Add(-2*time.Hour))
	s.apply(store, notifications.Mutation{Upserts: []notifications.PersistentEntry{active, recent, expired}}, retention)
	for _, value := range []float64{0.2, 0.6, 0.9} {
		active.Progress = &value
		s.apply(store, notifications.Mutation{Upserts: []notifications.PersistentEntry{active}}, retention)
	}
	entries := s.load(store, retention)
	s.Require().Len(entries, 2)
	byID := make(map[uint64]notifications.PersistentEntry)
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	s.Equal(0.9, *byID[active.ID].Progress)
	s.Contains(byID, recent.ID)
	s.NotContains(byID, expired.ID)
	newer := notificationEntry(base+4, notifications.Info, now)
	newest := notificationEntry(base+5, notifications.Warning, now.Add(time.Minute))
	s.apply(store, notifications.Mutation{Upserts: []notifications.PersistentEntry{newer, newest}}, retention)
	entries = s.load(store, retention)
	s.Require().Len(entries, 3) // Two completed entries plus one old active operation.
	for _, entry := range entries {
		s.NotEqual(recent.ID, entry.ID)
	}
}

func (s *NotificationStoreSuite) TestDeleteAndClearRejectStaleForeignOperationWrites() {
	for _, clear := range []bool{false, true} {
		s.Run(map[bool]string{false: "delete", true: "clear"}[clear], func() {
			env := Environment{StateHome: s.T().TempDir()}
			writer, remover := s.open(env), s.open(env)
			e := notificationEntry(s.reserve(writer)+1, notifications.Progress, time.Now())
			s.apply(writer, notifications.Mutation{
				Upserts: []notifications.PersistentEntry{e},
			}, notifications.Retention{})
			mutation := notifications.Mutation{Clear: clear}
			if !clear {
				mutation.Delete = []uint64{e.ID}
			}
			s.apply(remover, mutation, notifications.Retention{})
			e.Severity, e.CompletedAt, e.Read = notifications.Success, time.Now(), true
			s.apply(writer, notifications.Mutation{
				Upserts: []notifications.PersistentEntry{e},
			}, notifications.Retention{})
			s.Empty(s.load(remover, notifications.Retention{}))
		})
	}
}

func (s *NotificationStoreSuite) TestFailedMutationRollsBackClearAndClosedStoreIsExplicit() {
	ctx := context.Background()
	store := s.open(Environment{StateHome: s.T().TempDir()})
	e := notificationEntry(s.reserve(store)+1, notifications.Error, time.Now())
	e.Read = true
	s.apply(store, notifications.Mutation{Upserts: []notifications.PersistentEntry{e}}, notifications.Retention{})
	invalid := e
	invalid.Persistence = notifications.Session
	s.Error(store.Apply(ctx, notifications.Mutation{
		Clear: true, Upserts: []notifications.PersistentEntry{invalid},
	}, notifications.Retention{}))
	entries := s.load(store, notifications.Retention{})
	s.Require().Len(entries, 1)
	s.True(entries[0].Read)
	s.Require().NoError(store.Close(ctx))
	s.ErrorIs(store.Apply(ctx, notifications.Mutation{}, notifications.Retention{}), ErrClosed)
	_, err := store.LoadNotifications(ctx, notifications.Retention{})
	s.ErrorIs(err, ErrClosed)
}

func (s *NotificationStoreSuite) TestUnsupportedNotificationSchemaIsNotRepaired() {
	ctx := context.Background()
	env := Environment{StateHome: s.T().TempDir()}
	store := s.open(env)
	s.Require().NoError(store.Close(ctx))
	path, err := env.Path()
	s.Require().NoError(err)
	db, err := sql.Open("sqlite", path)
	s.Require().NoError(err)
	_, err = db.ExecContext(ctx, `DROP TABLE notification_meta;
		CREATE TABLE notification_meta(name INTEGER PRIMARY KEY, value TEXT) STRICT`)
	s.Require().NoError(err)
	s.Require().NoError(db.Close())
	before, err := os.ReadFile(path)
	s.Require().NoError(err)
	failed, err := Open(ctx, env)
	s.Error(err)
	s.Nil(failed)
	after, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(before, after)
}
