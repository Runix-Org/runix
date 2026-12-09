package shortcuts

import (
	"context"
	"path/filepath"
	"time"

	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/querykey"
	"runix/internal/usage"
)

func (s *ProviderSuite) TestCommittedDeletionForgetsOnlyQueryPreferences() {
	ctx := context.Background()
	root := s.T().TempDir()
	stateEnv := usage.Environment{StateHome: filepath.Join(root, "state")}
	contentEnv := datadb.Environment{DataHome: filepath.Join(root, "data")}
	owner, err := datadb.Open(ctx, contentEnv)
	s.Require().NoError(err)
	content, err := Open(ctx, owner)
	s.Require().NoError(err)
	item, err := content.Create(ctx, Shortcut{GroupID: GeneralGroupID, Name: "Saved", URL: "https://saved.invalid/"})
	s.Require().NoError(err)
	defer owner.Close(ctx)
	durable, err := usage.OpenPreferences(ctx, owner)
	s.Require().NoError(err)
	id := launchable.Identity{ProviderID: "shortcut", ItemID: item.ID}
	other := launchable.Identity{ProviderID: "desktop", ItemID: item.ID}
	key, ok := querykey.Prepare("saved")
	s.Require().True(ok)
	second, ok := querykey.Prepare("save")
	s.Require().True(ok)
	now := time.Now().UnixMilli()
	store, err := usage.Open(ctx, stateEnv)
	s.Require().NoError(err)
	for _, selection := range []usage.QuerySelection{
		{Key: key, Identity: id, TimeMS: now},
		{Key: second, Identity: id, TimeMS: now},
		{Key: key, Identity: other, TimeMS: now},
	} {
		_, err = store.SelectQueryPreference(ctx, selection)
		s.Require().NoError(err)
	}
	s.Require().NoError(store.Increment(ctx, usage.SuccessEvent{Identity: id, UnixMS: now}))
	_, err = durable.SetFavorite(ctx, id, true)
	s.Require().NoError(err)
	_, err = durable.SetAlias(ctx, id, "saved link")
	s.Require().NoError(err)
	s.Require().NoError(store.Close(ctx))

	session := usage.NewSession(stateEnv, func(context.Context) (usage.PreferenceStorage, error) {
		return durable, nil
	}, nil)
	defer session.Close()
	s.Require().Eventually(func() bool { return session.QueryPreferences().Known() }, time.Second, time.Millisecond)
	var admissionErr error
	provider := NewProvider(owner, nil, nil, nil, func(deleted launchable.Identity) {
		_, admissionErr = session.ForgetQueryPreferences(deleted)
	})
	updates := make(chan launchable.ProviderUpdate, 8)
	s.Require().NoError(provider.Start(ctx, func(update launchable.ProviderUpdate) { updates <- update }))
	defer provider.Close()
	s.initial(updates)
	s.ErrorIs(provider.Delete(ctx, item.ID, item.Revision+1), ErrConflict)
	s.Equal(3, session.QueryPreferences().Len())
	s.Require().NoError(provider.Delete(ctx, item.ID, item.Revision))
	s.Require().NoError(admissionErr)
	s.Empty(s.initial(updates).Items())
	s.Require().Eventually(func() bool { return session.QueryPreferences().Len() == 1 }, time.Second, time.Millisecond)
	_, present := session.QueryPreferences().Lookup(key, other)
	s.True(present)
	_, present = session.QueryPreferences().Lookup(key, id)
	s.False(present)
	_, present = session.QueryPreferences().Lookup(second, id)
	s.False(present)
	session.Close()

	reopened, err := usage.Open(ctx, stateEnv)
	s.Require().NoError(err)
	defer func() { s.NoError(reopened.Close(ctx)) }()
	preferences, err := reopened.LoadQueryPreferences(ctx, now)
	s.Require().NoError(err)
	s.Equal(1, preferences.Len())
	statistics, err := reopened.Load(ctx)
	s.Require().NoError(err)
	s.Equal(int64(1), statistics[id].Count)
	favorites, err := durable.LoadFavorites(ctx)
	s.Require().NoError(err)
	s.Equal([]launchable.Identity{id}, favorites)
	aliases, err := durable.LoadAliases(ctx)
	s.Require().NoError(err)
	s.Equal("saved link", aliases[id].Text)
}
