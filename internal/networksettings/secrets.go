package networksettings

import (
	"context"

	"runix/internal/secretstorage"
)

type secretStore interface {
	Probe(context.Context) (available, locked bool, err error)
	Get(context.Context, string) (string, bool, error)
	Put(context.Context, string, string, string, string) error
	Delete(context.Context, string) error
}

type sharedSecretStore struct{ manager *secretstorage.Manager }

func (s sharedSecretStore) Probe(ctx context.Context) (bool, bool, error) {
	available, locked, err := s.manager.Probe(ctx)
	return available, locked, err
}

func (s sharedSecretStore) Get(ctx context.Context, id string) (string, bool, error) {
	return s.manager.Get(ctx, id)
}

func (s sharedSecretStore) Put(ctx context.Context, id, endpoint, user, password string) error {
	return s.manager.Put(ctx, id, endpoint, user, password)
}

func (s sharedSecretStore) Delete(ctx context.Context, id string) error {
	return s.manager.Delete(ctx, id)
}
