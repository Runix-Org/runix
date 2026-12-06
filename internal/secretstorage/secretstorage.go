package secretstorage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"runix/internal/preferences"
)

const (
	modeKey        = "secret_storage_mode"
	localValuesKey = "secret_values"
	recordsKey     = "secret_records"
)

const (
	System = "system"
	Local  = "local"
)

var (
	ErrUnavailable = errors.New("the Secret Service is unavailable; start a session keyring or wallet")
	ErrCollection  = errors.New("the Secret Service has no default collection; " +
		"configure a default collection in your keyring")
	ErrLocked    = errors.New("the Secret Service is locked; unlock your keyring or wallet")
	ErrCancelled = errors.New("the Secret Service access was cancelled")
	ErrMissing   = errors.New("a saved secret reference is missing")
)

type Record struct {
	Reference  string            `json:"reference,omitempty"`
	Label      string            `json:"label,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

type Manager struct {
	opMu      sync.Mutex
	mu        sync.Mutex
	store     preferences.Values
	mode      string
	backend   backend
	cache     map[string]string
	first     bool
	firstErr  error
	warning   string
	ready     chan struct{}
	readyOnce sync.Once
}
type backend interface {
	Probe(context.Context) (bool, bool, error)
	Get(context.Context, string) (string, bool, error)
	Put(context.Context, string, Record, string) error
	Delete(context.Context, string) error
	Unlock(context.Context) error
}

func operationError(ctx context.Context, err error) error {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return ErrCancelled
	}
	return err
}

type referenceUnlocker interface {
	UnlockReference(context.Context, string) error
}

func New(store preferences.Values) (*Manager, error) { return newManager(store, dbusSecrets{}) }

func newManager(store preferences.Values, backend backend) (*Manager, error) {
	if store == nil {
		return nil, errors.New("secret storage requires a preference store")
	}
	m := &Manager{store: store, backend: backend, cache: make(map[string]string), ready: make(chan struct{})}
	values, err := store.Read()
	if err != nil {
		return nil, err
	}
	registry, err := decodeRecords(values[recordsKey])
	if err != nil {
		return nil, err
	}
	if len(values[modeKey]) != 0 {
		if err = json.Unmarshal(values[modeKey], &m.mode); err != nil || (m.mode != System && m.mode != Local) {
			return nil, errors.New("invalid saved secret storage mode")
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		available, _, _ := m.backend.Probe(ctx)
		cancel()
		if len(values["network_secret_ref"]) > 0 || available {
			m.mode = System
		} else {
			m.mode = Local
		}
	}
	legacyID := ""
	if len(values["network_secret_ref"]) > 0 {
		if err = json.Unmarshal(values["network_secret_ref"], &legacyID); err != nil {
			return nil, errors.New("invalid saved credential reference")
		}
	}
	changed := len(values[modeKey]) == 0
	if legacyID != "" {
		if _, exists := registry[legacyID]; !exists {
			var config struct {
				URL      string `json:"url"`
				Username string `json:"username"`
			}
			if len(values["network"]) > 0 {
				if err = json.Unmarshal(values["network"], &config); err != nil {
					return nil, errors.New("invalid saved network settings")
				}
			}
			registry[legacyID] = Record{
				Reference: legacyID, Label: "runix proxy credentials",
				Attributes: map[string]string{"endpoint": config.URL, "username": config.Username},
			}
			changed = true
		}
	}
	if changed {
		modeRaw, _ := json.Marshal(m.mode)
		err = store.Update(func(v map[string]json.RawMessage) error {
			if len(v[modeKey]) == 0 {
				v[modeKey] = modeRaw
			}
			if len(registry) == 0 {
				delete(v, recordsKey)
			} else {
				registryRaw, marshalErr := json.Marshal(registry)
				if marshalErr != nil {
					return marshalErr
				}
				v[recordsKey] = registryRaw
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if m.mode == Local {
		m.markReady()
	}
	return m, nil
}
func (m *Manager) markReady() { m.readyOnce.Do(func() { close(m.ready) }) }
func (m *Manager) WaitReady(ctx context.Context) error {
	if m.Mode() == Local {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.ready:
	}
	m.mu.Lock()
	err := m.firstErr
	m.mu.Unlock()
	return err
}

func (m *Manager) Ready() <-chan struct{} { return m.ready }
func (m *Manager) Mode() string           { m.mu.Lock(); defer m.mu.Unlock(); return m.mode }
func (m *Manager) Warning() string        { m.mu.Lock(); defer m.mu.Unlock(); return m.warning }
func (m *Manager) Close() {
	m.mu.Lock()
	for k := range m.cache {
		delete(m.cache, k)
	}
	m.mu.Unlock()
}

func (m *Manager) Probe(ctx context.Context) (bool, bool, error) {
	if m.Mode() == Local {
		return true, false, nil
	}
	return m.backend.Probe(ctx)
}

func (m *Manager) FirstShow(ctx context.Context) error {
	m.mu.Lock()
	if m.first {
		m.mu.Unlock()
		return m.WaitReady(ctx)
	}
	m.first = true
	m.mu.Unlock()
	m.opMu.Lock()
	defer m.opMu.Unlock()
	var err error
	values, readErr := m.store.Read()
	if readErr != nil {
		err = readErr
	} else {
		var records map[string]Record
		records, err = decodeRecords(values[recordsKey])
		if err == nil && m.Mode() == System {
			for _, record := range records {
				if record.Reference == "" {
					err = ErrMissing
					break
				}
				err = m.unlock(ctx, record.Reference)
				if err != nil {
					break
				}
			}
		}
	}
	m.mu.Lock()
	m.firstErr = err
	m.mu.Unlock()
	m.markReady()
	return err
}

func (m *Manager) Unlock(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	var err error
	if m.Mode() == System {
		values, readErr := m.store.Read()
		if readErr != nil {
			return readErr
		}
		records, readErr := decodeRecords(values[recordsKey])
		if readErr != nil {
			return readErr
		}
		if len(records) == 0 {
			err = m.unlock(ctx, "")
		}
		for _, record := range records {
			if record.Reference == "" {
				err = ErrMissing
				break
			}
			if err = m.unlock(ctx, record.Reference); err != nil {
				break
			}
		}
	}
	m.mu.Lock()
	m.firstErr = err
	m.mu.Unlock()
	m.markReady()
	return err
}

func (m *Manager) unlock(ctx context.Context, id string) error {
	if m.Mode() == Local {
		return nil
	}
	available, locked, err := m.backend.Probe(ctx)
	if ctx.Err() != nil {
		return ErrCancelled
	}
	if errors.Is(err, ErrCollection) {
		return ErrCollection
	}
	if err != nil || !available {
		return ErrUnavailable
	}
	if locked || id != "" {
		if refUnlocker, ok := m.backend.(referenceUnlocker); ok && id != "" {
			err = refUnlocker.UnlockReference(ctx, id)
		} else if locked {
			err = m.backend.Unlock(ctx)
		}
		if err != nil {
			return operationError(ctx, err)
		}
	}
	available, locked, err = m.backend.Probe(ctx)
	if ctx.Err() != nil {
		return ErrCancelled
	}
	if errors.Is(err, ErrCollection) {
		return ErrCollection
	}
	if err != nil || !available {
		return ErrUnavailable
	}
	if locked {
		return ErrLocked
	}
	return nil
}

func (m *Manager) Cache(id, secret string) {
	if id == "" || secret == "" {
		return
	}
	m.mu.Lock()
	m.cache[id] = secret
	m.mu.Unlock()
}

func decodeRecords(raw json.RawMessage) (map[string]Record, error) {
	records := map[string]Record{}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &records); err != nil {
			return nil, errors.New("invalid saved secret registry")
		}
	}
	return records, nil
}

func (m *Manager) GetUncached(ctx context.Context, id string) (string, bool, error) {
	values, err := m.store.Read()
	if err != nil {
		return "", false, err
	}
	mode := m.Mode()
	if len(values[modeKey]) != 0 {
		if err = json.Unmarshal(values[modeKey], &mode); err != nil {
			return "", false, errors.New("invalid saved secret storage mode")
		}
	}
	if mode != System && mode != Local {
		return "", false, errors.New("invalid saved secret storage mode")
	}
	if mode == Local {
		secrets := map[string]string{}
		if len(values[localValuesKey]) != 0 {
			if err = json.Unmarshal(values[localValuesKey], &secrets); err != nil {
				return "", false, errors.New("invalid local secret values")
			}
		}
		secret, ok := secrets[id]
		return secret, ok, nil
	}
	records, err := decodeRecords(values[recordsKey])
	if err != nil {
		return "", false, err
	}
	record, ok := records[id]
	if !ok {
		return "", false, ErrMissing
	}
	if record.Reference == "" {
		return "", false, ErrMissing
	}
	return m.backend.Get(ctx, record.Reference)
}

func (m *Manager) Get(ctx context.Context, id string) (string, bool, error) {
	m.mu.Lock()
	if secret, ok := m.cache[id]; ok {
		m.mu.Unlock()
		return secret, true, nil
	}
	m.mu.Unlock()
	secret, ok, err := m.GetUncached(ctx, id)
	if err == nil && ok {
		m.mu.Lock()
		m.cache[id] = secret
		m.mu.Unlock()
	}
	return secret, ok, err
}

func (m *Manager) Forget(id string) { m.mu.Lock(); delete(m.cache, id); m.mu.Unlock() }

func (m *Manager) Put(ctx context.Context, id, endpoint, user, secret string) error {
	return m.Commit(ctx, id, Record{
		Label:      "runix proxy credentials",
		Attributes: map[string]string{"endpoint": endpoint, "username": user},
	}, secret, nil, nil)
}

func randomReference() (string, error) {
	var random [24]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return "runix-secret-" + hex.EncodeToString(random[:]), nil
}

// Commit stages a secret, then commits it with domain settings in one DATA transaction.
func (m *Manager) Commit(ctx context.Context, id string, record Record, secret string, remove []string,
	mutate func(map[string]json.RawMessage) error,
) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if ctx.Err() != nil {
		return ErrCancelled
	}
	if secret != "" && id == "" {
		return errors.New("secret identifier is required")
	}
	m.mu.Lock()
	mode := m.mode
	m.mu.Unlock()
	if mode == System && secret != "" {
		if unlockErr := m.unlock(ctx, ""); unlockErr != nil {
			return unlockErr
		}
	}
	values, err := m.store.Read()
	if err != nil {
		return err
	}
	records, err := decodeRecords(values[recordsKey])
	if err != nil {
		return err
	}
	local := map[string]string{}
	if len(values[localValuesKey]) > 0 {
		if err = json.Unmarshal(values[localValuesKey], &local); err != nil {
			return errors.New("invalid local secret values")
		}
	}
	oldReferences := map[string]string{}
	for _, removeID := range remove {
		if old := records[removeID].Reference; old != "" {
			oldReferences[old] = old
		}
		delete(records, removeID)
		delete(local, removeID)
	}
	newReference := ""
	if id != "" {
		current, exists := records[id]
		if secret != "" {
			if mode == System {
				newReference, err = randomReference()
				if err != nil {
					return err
				}
				if err = m.backend.Put(ctx, newReference, record, secret); err != nil {
					m.cleanupReferences([]string{newReference})
					return operationError(ctx, err)
				}
				if current.Reference != "" {
					oldReferences[current.Reference] = current.Reference
				}
				record.Reference = newReference
			} else {
				record.Reference = ""
				local[id] = secret
			}
		} else if !exists {
			return errors.New("saved secret reference is missing")
		} else {
			record = current
		}
		records[id] = record
	}
	if ctx.Err() != nil {
		if newReference != "" {
			m.cleanupReferences([]string{newReference})
		}
		return ErrCancelled
	}
	commitErr := m.store.Update(func(v map[string]json.RawMessage) error {
		if len(records) == 0 {
			delete(v, recordsKey)
		} else {
			registry, marshalErr := json.Marshal(records)
			if marshalErr != nil {
				return marshalErr
			}
			v[recordsKey] = registry
		}
		if len(local) == 0 {
			delete(v, localValuesKey)
		} else {
			raw, marshalErr := json.Marshal(local)
			if marshalErr != nil {
				return marshalErr
			}
			v[localValuesKey] = raw
		}
		if mutate != nil {
			return mutate(v)
		}
		return nil
	})
	if commitErr != nil {
		if newReference != "" {
			m.cleanupReferences([]string{newReference})
		}
		return commitErr
	}
	for _, removeID := range remove {
		m.Forget(removeID)
	}
	if id != "" {
		m.Forget(id)
	}
	if mode == System && len(oldReferences) > 0 {
		refs := make([]string, 0, len(oldReferences))
		for ref := range oldReferences {
			refs = append(refs, ref)
		}
		m.cleanupReferences(refs)
	}
	return nil
}

func (m *Manager) cleanupReferences(references []string) {
	var first error
	for _, reference := range references {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := m.backend.Delete(ctx, reference)
		cancel()
		if err != nil && first == nil {
			first = err
		}
	}
	if first != nil {
		m.mu.Lock()
		m.warning = "Some unused keyring entries could not be removed. Remove unused runix entries in your keyring."
		m.mu.Unlock()
	}
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	return m.Commit(ctx, "", Record{}, "", []string{id}, nil)
}

func (m *Manager) SetMode(ctx context.Context, mode string) error {
	if mode != System && mode != Local {
		return errors.New("invalid secret storage mode")
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if ctx.Err() != nil {
		return ErrCancelled
	}
	m.mu.Lock()
	old := m.mode
	m.mu.Unlock()
	if mode == old {
		return nil
	}
	values, err := m.store.Read()
	if err != nil {
		return err
	}
	records, err := decodeRecords(values[recordsKey])
	if err != nil {
		return err
	}
	local := map[string]string{}
	if len(values[localValuesKey]) > 0 {
		if err = json.Unmarshal(values[localValuesKey], &local); err != nil {
			return errors.New("invalid local secret values")
		}
	}
	refs := make([]string, 0, len(records))
	for _, record := range records {
		if record.Reference != "" {
			refs = append(refs, record.Reference)
		}
	}
	if len(records) > 0 && old == System {
		for id, record := range records {
			if m.cached(id) == "" {
				if err = m.unlock(ctx, record.Reference); err != nil {
					return err
				}
			}
		}
	}
	staged := make([]string, 0, len(records))
	secrets := make(map[string]string, len(records))
	if old == Local && mode == System {
		available, locked, probeErr := m.backend.Probe(ctx)
		if ctx.Err() != nil {
			return ErrCancelled
		}
		if errors.Is(probeErr, ErrCollection) {
			return ErrCollection
		}
		if probeErr != nil || !available {
			return ErrUnavailable
		}
		if locked {
			if err = m.backend.Unlock(ctx); err != nil {
				return operationError(ctx, err)
			}
			available, locked, probeErr = m.backend.Probe(ctx)
			if ctx.Err() != nil {
				return ErrCancelled
			}
			if errors.Is(probeErr, ErrCollection) {
				return ErrCollection
			}
			if probeErr != nil || !available {
				return ErrUnavailable
			}
			if locked {
				return ErrLocked
			}
		}
	}
	for id, record := range records {
		var secret string
		if old == System {
			secret = m.cached(id)
			if secret == "" {
				var found bool
				secret, found, err = m.backend.Get(ctx, record.Reference)
				if err != nil {
					return operationError(ctx, err)
				}
				if !found {
					return errors.New("a saved secret is missing from the keyring")
				}
			}
		} else {
			var exists bool
			secret, exists = local[id]
			if !exists {
				return errors.New("a saved local secret is missing from DATA")
			}
		}
		secrets[id] = secret
	}
	for id, record := range records {
		if mode == System {
			ref, refErr := randomReference()
			if refErr != nil {
				m.cleanupReferences(staged)
				return refErr
			}
			if err = m.backend.Put(ctx, ref, record, secrets[id]); err != nil {
				staged = append(staged, ref)
				m.cleanupReferences(staged)
				return operationError(ctx, err)
			}
			staged = append(staged, ref)
			record.Reference = ref
			records[id] = record
		} else {
			record.Reference = ""
			records[id] = record
		}
	}
	if ctx.Err() != nil {
		m.cleanupReferences(staged)
		return ErrCancelled
	}
	modeRaw, _ := json.Marshal(mode)
	err = m.store.Update(func(v map[string]json.RawMessage) error {
		v[modeKey] = modeRaw
		if len(records) == 0 {
			delete(v, recordsKey)
		} else {
			registry, marshalErr := json.Marshal(records)
			if marshalErr != nil {
				return marshalErr
			}
			v[recordsKey] = registry
		}
		if mode == Local && len(secrets) > 0 {
			raw, marshalErr := json.Marshal(secrets)
			if marshalErr != nil {
				return marshalErr
			}
			v[localValuesKey] = raw
		} else {
			delete(v, localValuesKey)
		}
		return nil
	})
	if err != nil {
		m.cleanupReferences(staged)
		return err
	}
	m.mu.Lock()
	m.mode = mode
	m.firstErr = nil
	for id := range m.cache {
		if _, exists := records[id]; !exists {
			delete(m.cache, id)
		}
	}
	m.mu.Unlock()
	m.markReady()
	if old == System && mode == Local {
		m.cleanupReferences(refs)
	}
	return nil
}

func (m *Manager) cached(id string) string { m.mu.Lock(); defer m.mu.Unlock(); return m.cache[id] }
