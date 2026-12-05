package usage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/querykey"
)

type activationLearningSuite struct{ suite.Suite }

func TestActivationLearningSuite(t *testing.T) { suite.Run(t, new(activationLearningSuite)) }

type activationFailureStore struct {
	*Store
	learningLoadErr, learningWriteErr, usageErr error
}

func (s *activationFailureStore) LoadQueryPreferences(ctx context.Context, nowMS int64) (*QueryPreferences, error) {
	if s.learningLoadErr != nil {
		return nil, s.learningLoadErr
	}
	return s.Store.LoadQueryPreferences(ctx, nowMS)
}

func (s *activationFailureStore) SelectQueryPreference(
	ctx context.Context, value QuerySelection,
) (*QueryPreferences, error) {
	if s.learningWriteErr != nil {
		return nil, s.learningWriteErr
	}
	return s.Store.SelectQueryPreference(ctx, value)
}

func (s *activationFailureStore) Increment(ctx context.Context, event SuccessEvent) error {
	if s.usageErr != nil {
		return s.usageErr
	}
	return s.Store.Increment(ctx, event)
}

func (s *activationLearningSuite) TestUsageAndLearningCommitsFailIndependently() {
	for _, failure := range []string{"none", "learning load", "learning write", "usage write"} {
		s.Run(failure, func() {
			ctx := context.Background()
			env := Environment{StateHome: s.T().TempDir()}
			store, err := Open(ctx, env)
			s.Require().NoError(err)
			now := time.Now().UnixMilli()
			key, eligible := querykey.Prepare("c")
			s.Require().True(eligible)
			competitor := launchable.Identity{ProviderID: "desktop", ItemID: "calendar.desktop"}
			chosen := launchable.Identity{ProviderID: "desktop", ItemID: "calculator.desktop"}
			_, err = store.SelectQueryPreference(ctx, QuerySelection{Key: key, Identity: competitor, TimeMS: now})
			s.Require().NoError(err)
			wrapped := &activationFailureStore{Store: store}
			switch failure {
			case "learning load":
				wrapped.learningLoadErr = errors.New("query preference load failed")
			case "learning write":
				wrapped.learningWriteErr = errors.New("query preference commit failed")
			case "usage write":
				wrapped.usageErr = errors.New("usage commit failed")
			}
			session := newSessionAt(nil, func(context.Context) (sessionStore, error) { return wrapped, nil },
				func() time.Time { return time.UnixMilli(now) })
			defer session.Close()
			s.Require().Eventually(func() bool {
				view := session.QueryPreferences()
				return view.Known() || view.Err() != nil
			}, time.Second, time.Millisecond)
			before := session.QueryPreferences()
			session.Success(launchable.Activation{
				Target: launchable.Target{Identity: chosen, Generation: 9},
				Query: launchable.QueryContext{
					Key: key, QueryRevision: 4, ProjectionRevision: 8,
					EventRevision: session.NextLearningRevision(), RelevanceClass: 4,
				},
			})
			s.Equal(int64(1), session.Snapshot().Counts[chosen.String()])
			if failure == "learning load" {
				s.Contains(session.Snapshot().Warning, "Query preferences could not be")
			} else {
				s.Require().Eventually(func() bool {
					operation := session.QueryPreferences().Operation()
					return operation.ID != 0 && !operation.Pending
				}, time.Second, time.Millisecond)
				if failure == "learning write" {
					s.Equal(before.Revision(), session.QueryPreferences().Revision())
					s.Contains(session.Snapshot().Warning, "Query preferences could not be saved")
				}
			}
			session.Close()
			persisted, err := Open(ctx, env)
			s.Require().NoError(err)
			defer func() { s.NoError(persisted.Close(ctx)) }()
			counts, err := persisted.Load(ctx)
			s.Require().NoError(err)
			if failure == "usage write" {
				s.NotContains(counts, chosen)
				s.Contains(session.Snapshot().Warning, "Launch statistics could not be saved")
			} else {
				s.Equal(int64(1), counts[chosen].Count)
				s.Equal(now, counts[chosen].LastSuccess.Int64)
			}
			preferences, err := persisted.LoadQueryPreferences(ctx, now)
			s.Require().NoError(err)
			selection, learned := preferences.Lookup(key, chosen)
			old, found := preferences.Lookup(key, competitor)
			s.True(found)
			if failure == "learning load" || failure == "learning write" {
				s.False(learned)
				s.Equal(1.0, old.Strength)
			} else {
				s.True(learned)
				s.Equal(QueryPreference{Strength: 1, ReferenceMS: now, LastSelectionMS: now}, selection)
				s.Equal(0.65, old.Strength)
			}
		})
	}
}

func (s *activationLearningSuite) TestExcludedOriginsKeepUsageWithoutSavingQueryPreferences() {
	ctx := context.Background()
	env := Environment{StateHome: s.T().TempDir()}
	session := NewSession(env, openTestPreferenceOpener(s.T(), env), nil)
	defer session.Close()
	s.Require().Eventually(func() bool { return session.QueryPreferences().Known() }, time.Second, time.Millisecond)
	key, eligible := querykey.Prepare("code")
	s.Require().True(eligible)
	for _, origin := range []string{
		"direct", "home", "exact alias", "alias prefix", "repair", "corrected", "repair-kind", "stale",
	} {
		query := launchable.QueryContext{
			Key: key, QueryRevision: 1, ProjectionRevision: 2,
			EventRevision: session.NextLearningRevision(), RelevanceClass: 4,
		}
		switch origin {
		case "direct":
			query = launchable.QueryContext{}
		case "home":
			query.Key = querykey.Key{}
		case "exact alias":
			query.RelevanceClass = 1
		case "alias prefix":
			query.RelevanceClass = 2
		case "repair":
			query.RelevanceClass, query.Repair = 8, true
		case "corrected":
			query.Repair = true
		case "repair-kind":
			query.RepairKind = "layout"
		case "stale":
			query.ProjectionRevision = 0
		}
		session.Success(launchable.Activation{
			Target: launchable.Target{Identity: launchable.Identity{ProviderID: "fixture", ItemID: origin}},
			Query:  query,
		})
	}
	session.Close()
	store, err := Open(ctx, env)
	s.Require().NoError(err)
	defer func() { s.NoError(store.Close(ctx)) }()
	preferences, err := store.LoadQueryPreferences(ctx, time.Now().UnixMilli())
	s.Require().NoError(err)
	s.Zero(preferences.Len())
	counts, err := store.Load(ctx)
	s.Require().NoError(err)
	for _, origin := range []string{
		"direct", "home", "exact alias", "alias prefix", "repair", "corrected", "repair-kind", "stale",
	} {
		s.Equal(int64(1), counts[launchable.Identity{ProviderID: "fixture", ItemID: origin}].Count)
	}
}
