package secretstorage

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/suite"
)

type secretManagerSuite struct{ suite.Suite }

type valuesStore struct {
	mu     sync.Mutex
	values map[string]json.RawMessage
}

func (s *valuesStore) Read() (map[string]json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := make(map[string]json.RawMessage, len(s.values))
	for key, value := range s.values {
		values[key] = append(json.RawMessage(nil), value...)
	}
	return values, nil
}

func (s *valuesStore) Update(change func(map[string]json.RawMessage) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	values := make(map[string]json.RawMessage, len(s.values))
	for key, value := range s.values {
		values[key] = append(json.RawMessage(nil), value...)
	}
	if err := change(values); err != nil {
		return err
	}
	s.values = values
	return nil
}

type memoryBackend struct {
	locked      bool
	unavailable bool
	password    string
	secrets     map[string]string
	puts        int
	deletes     int
	putErr      error
	deleteErr   error
	unlockCalls int
	unlockErr   error
}

func (b *memoryBackend) Probe(context.Context) (bool, bool, error) {
	return !b.unavailable, b.locked, nil
}

func (b *memoryBackend) Get(_ context.Context, id string) (string, bool, error) {
	secret, ok := b.secrets[id]
	if b.secrets == nil {
		secret, ok = b.password, b.password != ""
	}
	return secret, ok, nil
}

func (b *memoryBackend) Put(_ context.Context, id string, _ Record, password string) error {
	if b.putErr != nil {
		return b.putErr
	}
	if b.secrets == nil {
		b.secrets = make(map[string]string)
	}
	b.secrets[id] = password
	b.password = password
	b.puts++
	return nil
}

func (b *memoryBackend) Delete(_ context.Context, id string) error {
	if b.deleteErr != nil {
		b.deletes++
		return b.deleteErr
	}
	delete(b.secrets, id)
	b.password = ""
	b.deletes++
	return nil
}

func (b *memoryBackend) Unlock(context.Context) error {
	b.unlockCalls++
	if b.unlockErr != nil {
		return b.unlockErr
	}
	b.locked = false
	return nil
}

type referenceBackend struct {
	memoryBackend
	unlocked []string
}

func (b *referenceBackend) UnlockReference(_ context.Context, reference string) error {
	b.unlocked = append(b.unlocked, reference)
	return nil
}

func (s *secretManagerSuite) manager(store *valuesStore, mode string, backend *memoryBackend) *Manager {
	return &Manager{
		store: store, mode: mode, backend: backend, cache: make(map[string]string), ready: make(chan struct{}),
	}
}

func (s *secretManagerSuite) TestFirstInitializationUsesServiceReachabilityEvenWhenLocked() {
	available := &memoryBackend{locked: true}
	manager, err := newManager(&valuesStore{}, available)
	s.Require().NoError(err)
	s.Equal(System, manager.Mode())
	s.Zero(available.unlockCalls)

	unavailable, err := newManager(&valuesStore{}, &memoryBackend{unavailable: true})
	s.Require().NoError(err)
	s.Equal(Local, unavailable.Mode())
}

func (s *secretManagerSuite) TestNewImportsLegacyReferenceWithEndpointAndUsername() {
	const id = "runix-proxy-example-reference"
	mode, _ := json.Marshal(System)
	reference, _ := json.Marshal(id)
	config := json.RawMessage(`{"url":"http://proxy.example:8080","username":"alice"}`)
	store := &valuesStore{values: map[string]json.RawMessage{
		modeKey: mode, "network_secret_ref": reference, "network": config,
	}}
	manager, err := newManager(store, &memoryBackend{unavailable: true})
	s.Require().NoError(err)
	s.Equal(System, manager.Mode())
	values, err := store.Read()
	s.Require().NoError(err)
	var records map[string]Record
	s.Require().NoError(json.Unmarshal(values[recordsKey], &records))
	s.Equal(id, records[id].Reference)
	s.Equal("http://proxy.example:8080", records[id].Attributes["endpoint"])
	s.Equal("alice", records[id].Attributes["username"])
}

func (s *secretManagerSuite) TestCommitKeepsLocalSecretAndSettingsAtomic() {
	mode, _ := json.Marshal(Local)
	store := &valuesStore{values: map[string]json.RawMessage{modeKey: mode}}
	manager := s.manager(store, Local, &memoryBackend{})
	change := func(values map[string]json.RawMessage) error {
		values["network"] = json.RawMessage(`{"mode":"custom"}`)
		values["network_secret_ref"] = json.RawMessage(`"proxy"`)
		return context.Canceled
	}
	s.ErrorIs(manager.Commit(
		context.Background(), "proxy", Record{Label: "proxy"}, "private-value", nil, change,
	), context.Canceled)
	values, err := store.Read()
	s.Require().NoError(err)
	s.NotContains(values, localValuesKey)
	s.NotContains(values, recordsKey)
	s.NotContains(values, "network")

	change = func(values map[string]json.RawMessage) error {
		values["network"] = json.RawMessage(`{"mode":"custom"}`)
		values["network_secret_ref"] = json.RawMessage(`"proxy"`)
		return nil
	}
	s.Require().NoError(manager.Commit(
		context.Background(), "proxy", Record{Label: "proxy"}, "private-value", nil, change,
	))
	values, err = store.Read()
	s.Require().NoError(err)
	var secrets map[string]string
	s.Require().NoError(json.Unmarshal(values[localValuesKey], &secrets))
	s.Equal("private-value", secrets["proxy"])
	s.Contains(values, "network")

	clear := func(values map[string]json.RawMessage) error {
		delete(values, "network")
		delete(values, "network_secret_ref")
		return nil
	}
	s.Require().NoError(manager.Commit(context.Background(), "", Record{}, "", []string{"proxy"}, clear))
	values, err = store.Read()
	s.Require().NoError(err)
	s.NotContains(values, "network")
	s.NotContains(values, "network_secret_ref")
	s.NotContains(values, recordsKey)
	s.NotContains(values, localValuesKey)
}

func (s *secretManagerSuite) TestFirstShowDoesNotUnlockWithoutSavedSecretReferences() {
	backend := &memoryBackend{locked: true}
	manager := s.manager(&valuesStore{}, System, backend)
	s.NoError(manager.FirstShow(context.Background()))
	s.Zero(backend.unlockCalls)
	s.NoError(manager.WaitReady(context.Background()))
}

func (s *secretManagerSuite) TestFirstShowUnlocksEverySavedReference() {
	registry, err := json.Marshal(map[string]Record{
		"proxy":                {Reference: "proxy-reference"},
		"inactive-integration": {Reference: "inactive-reference"},
	})
	s.Require().NoError(err)
	store := &valuesStore{values: map[string]json.RawMessage{
		modeKey: json.RawMessage(`"system"`), recordsKey: registry,
	}}
	backend := &referenceBackend{}
	manager, err := newManager(store, backend)
	s.Require().NoError(err)
	s.Require().NoError(manager.FirstShow(s.T().Context()))
	s.ElementsMatch([]string{"proxy-reference", "inactive-reference"}, backend.unlocked)
	s.NoError(manager.WaitReady(s.T().Context()))
}

func (s *secretManagerSuite) TestUnavailableDestinationDoesNotChangeEmptyLocalStore() {
	store := &valuesStore{values: map[string]json.RawMessage{modeKey: json.RawMessage(`"local"`)}}
	manager := s.manager(store, Local, &memoryBackend{unavailable: true})
	s.ErrorIs(manager.SetMode(s.T().Context(), System), ErrUnavailable)
	s.Equal(Local, manager.Mode())
	values, err := store.Read()
	s.Require().NoError(err)
	s.JSONEq(`"local"`, string(values[modeKey]))
}

func (s *secretManagerSuite) TestModeMigrationMovesSecretBeforeCleaningOldStore() {
	const id = "runix-proxy-example-reference"
	local, _ := json.Marshal(map[string]string{id: "private-value"})
	ref, _ := json.Marshal(id)
	config := json.RawMessage(`{"url":"http://proxy.example:8080","username":"alice"}`)
	records, _ := json.Marshal(map[string]Record{id: {
		Label:      "proxy",
		Attributes: map[string]string{"endpoint": "http://proxy.example:8080", "username": "alice"},
	}})
	store := &valuesStore{values: map[string]json.RawMessage{
		localValuesKey: local, recordsKey: records, "network_secret_ref": ref, "network": config,
	}}
	backend := &memoryBackend{}
	manager := s.manager(store, Local, backend)

	s.Require().NoError(manager.SetMode(context.Background(), System))
	s.Equal(System, manager.Mode())
	s.Equal(1, backend.puts)
	s.Equal("private-value", backend.password)
	values, err := store.Read()
	s.Require().NoError(err)
	s.NotContains(values, localValuesKey, "local secret values must be removed after migration")

	s.Require().NoError(manager.SetMode(context.Background(), Local))
	s.Equal(Local, manager.Mode())
	s.Equal(1, backend.deletes)
	values, err = store.Read()
	s.Require().NoError(err)
	var secrets map[string]string
	s.Require().NoError(json.Unmarshal(values[localValuesKey], &secrets))
	s.Equal("private-value", secrets[id])
}

func (s *secretManagerSuite) TestModeMigrationMovesEveryRegisteredSecret() {
	localSecrets := map[string]string{"proxy": "proxy-value", "translator": "translator-value"}
	local, _ := json.Marshal(localSecrets)
	registry := map[string]Record{
		"proxy": {
			Label:      "proxy",
			Attributes: map[string]string{"endpoint": "http://proxy.example:8080", "username": "alice"},
		},
		"translator": {Label: "translator", Attributes: map[string]string{"provider": "example"}},
	}
	records, _ := json.Marshal(registry)
	store := &valuesStore{values: map[string]json.RawMessage{localValuesKey: local, recordsKey: records}}
	backend := &memoryBackend{}
	manager := s.manager(store, Local, backend)

	s.Require().NoError(manager.SetMode(context.Background(), System))
	s.Equal(2, backend.puts)
	values, err := store.Read()
	s.Require().NoError(err)
	s.NotContains(values, localValuesKey)
	s.Require().NoError(json.Unmarshal(values[recordsKey], &registry))
	restarted, err := newManager(store, backend)
	s.Require().NoError(err)
	s.Equal(System, restarted.Mode())
	for id, expected := range localSecrets {
		secret, found, readErr := restarted.Get(s.T().Context(), id)
		s.Require().NoError(readErr)
		s.True(found)
		s.Equal(expected, secret)
	}
	for id, expected := range localSecrets {
		record := registry[id]
		s.NotEmpty(record.Reference)
		s.NotEqual(id, record.Reference)
		s.Equal(expected, backend.secrets[record.Reference])
	}

	s.Require().NoError(manager.SetMode(context.Background(), Local))
	s.Equal(2, backend.deletes)
	values, err = store.Read()
	s.Require().NoError(err)
	var restored map[string]string
	s.Require().NoError(json.Unmarshal(values[localValuesKey], &restored))
	s.Equal(localSecrets, restored)
	restarted, err = newManager(store, backend)
	s.Require().NoError(err)
	s.Equal(Local, restarted.Mode())
}

func (s *secretManagerSuite) TestCommittedMigrationReportsFailedKeyringCleanup() {
	registry, _ := json.Marshal(map[string]Record{"proxy": {Reference: "external-ref"}})
	store := &valuesStore{values: map[string]json.RawMessage{recordsKey: registry}}
	backend := &memoryBackend{secrets: map[string]string{"external-ref": "private-value"}, deleteErr: context.Canceled}
	manager := s.manager(store, System, backend)

	s.Require().NoError(manager.SetMode(context.Background(), Local))
	s.Equal(Local, manager.Mode())
	s.NotEmpty(manager.Warning())
	s.NotContains(manager.Warning(), "private-value")
	s.Equal("private-value", backend.secrets["external-ref"])
	values, err := store.Read()
	s.Require().NoError(err)
	var localSecrets map[string]string
	s.Require().NoError(json.Unmarshal(values[localValuesKey], &localSecrets))
	s.Equal("private-value", localSecrets["proxy"])
}

func (s *secretManagerSuite) TestFailedDestinationMigrationPreservesLocalSecrets() {
	localSecrets := map[string]string{"proxy": "private-value"}
	local, _ := json.Marshal(localSecrets)
	registry, _ := json.Marshal(map[string]Record{"proxy": {Label: "proxy"}})
	store := &valuesStore{values: map[string]json.RawMessage{localValuesKey: local, recordsKey: registry}}
	backend := &memoryBackend{putErr: context.Canceled}
	manager := s.manager(store, Local, backend)

	s.ErrorIs(manager.SetMode(context.Background(), System), ErrCancelled)
	s.Equal(Local, manager.Mode())
	values, err := store.Read()
	s.Require().NoError(err)
	s.Equal(json.RawMessage(local), values[localValuesKey])
	s.Equal(json.RawMessage(registry), values[recordsKey])
	s.Empty(backend.secrets)
}

func (s *secretManagerSuite) TestFirstShowCancellationReleasesWaitersAndExplicitUnlockRetries() {
	const logicalID = "proxy"
	secretRef, _ := json.Marshal(map[string]Record{logicalID: {Reference: "runix-proxy-example-reference"}})
	ref, _ := json.Marshal("runix-proxy-example-reference")
	store := &valuesStore{values: map[string]json.RawMessage{recordsKey: secretRef, "network_secret_ref": ref}}
	backend := &memoryBackend{locked: true, unlockErr: ErrCancelled}
	synctest.Test(s.T(), func(t *testing.T) {
		manager := s.manager(store, System, backend)
		result := make(chan error, 1)
		go func() { result <- manager.WaitReady(t.Context()) }()
		synctest.Wait()
		select {
		case err := <-result:
			t.Fatalf("WaitReady returned before first show: %v", err)
		default:
		}
		s.ErrorIs(manager.FirstShow(t.Context()), ErrCancelled)
		s.ErrorIs(<-result, ErrCancelled)
		backend.unlockErr = nil
		s.NoError(manager.Unlock(t.Context()))
		s.NoError(manager.WaitReady(t.Context()))
	})
}

func (s *secretManagerSuite) TestCachedSecretRemainsAvailableAfterKeyringRelocks() {
	backend := &memoryBackend{locked: true}
	manager := s.manager(&valuesStore{}, System, backend)
	manager.Cache("proxy", "private-value")
	password, found, err := manager.Get(context.Background(), "proxy")
	s.Require().NoError(err)
	s.True(found)
	s.Equal("private-value", password)
	backend.locked = true
	password, found, err = manager.Get(context.Background(), "proxy")
	s.Require().NoError(err)
	s.True(found)
	s.Equal("private-value", password)
}

func (s *secretManagerSuite) TestFailedMigrationLeavesSelectedModeUnchanged() {
	const id = "runix-proxy-example-reference"
	ref, _ := json.Marshal(id)
	config := json.RawMessage(`{"url":"http://proxy.example:8080","username":"alice"}`)
	records, _ := json.Marshal(map[string]Record{id: {Reference: id}})
	store := &valuesStore{values: map[string]json.RawMessage{
		recordsKey: records, "network_secret_ref": ref, "network": config,
	}}
	backend := &memoryBackend{locked: true, unlockErr: ErrCancelled}
	manager := s.manager(store, System, backend)

	err := manager.SetMode(context.Background(), Local)
	s.ErrorIs(err, ErrCancelled)
	s.Equal(System, manager.Mode())
	values, readErr := store.Read()
	s.Require().NoError(readErr)
	s.NotContains(values, localValuesKey)
}

func TestSecretManagerSuite(t *testing.T) { suite.Run(t, new(secretManagerSuite)) }
