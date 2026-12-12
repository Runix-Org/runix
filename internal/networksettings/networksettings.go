package networksettings

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"runix/internal/preferences"
	"runix/internal/secretstorage"
)

const (
	preferenceKey = "network"
	secretRefKey  = "network_secret_ref"
)

// ErrValidation identifies input errors that belong in the form, not notification history.
var ErrValidation = errors.New("invalid proxy settings")

type Config struct {
	Mode     string `json:"mode"`
	URL      string `json:"url"`
	Username string `json:"username"`
}
type State struct {
	Config        Config `json:"config"`
	AuthAvailable bool   `json:"auth_available"`
	HasPassword   bool   `json:"has_password"`
	Warning       string `json:"warning"`
}
type Manager struct {
	saveMu      sync.Mutex
	mu          sync.RWMutex
	store       preferences.Values
	config      Config
	secretID    string
	password    string
	client      *http.Client
	dynamic     *dynamicTransport
	secrets     secretStore
	shared      *secretstorage.Manager
	closed      bool
	warning     string
	ready       chan struct{}
	wake        chan struct{}
	subscribers map[chan struct{}]struct{}
	revision    uint64
}

type ProxyPolicy struct {
	Revision uint64
	Mode     string
	Reason   string
}

// PolicyRevision returns the revision of the committed network configuration.
func (m *Manager) PolicyRevision() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.revision
}

// ProxyStatus resolves whether every HTTPS recipient has an applicable proxy.
// It does not access credentials or perform network requests.
func (m *Manager) ProxyStatus(recipients []string) ProxyPolicy {
	m.mu.RLock()
	cfg, revision := m.config, m.revision
	m.mu.RUnlock()
	policy := ProxyPolicy{Revision: revision, Mode: cfg.Mode}
	if cfg.Mode == "direct" || (cfg.Mode != "system" && cfg.Mode != "custom") {
		policy.Reason = "No proxy is configured"
		return policy
	}
	for _, recipient := range recipients {
		u, err := url.Parse("https://" + recipient)
		if err != nil || u.Hostname() == "" {
			policy.Reason = "A required HTTPS proxy recipient is invalid"
			return policy
		}
		if bypass(u.Hostname()) {
			policy.Reason = "The required recipient is excluded by the existing local bypass policy"
			return policy
		}
		if cfg.Mode == "system" {
			proxy, err := http.ProxyFromEnvironment(&http.Request{URL: u})
			if err != nil {
				policy.Reason = "The environment proxy configuration is invalid"
				return policy
			}
			if proxy == nil {
				policy.Reason = "The environment has no applicable proxy for a required recipient"
				return policy
			}
		}
	}
	if cfg.Mode == "custom" {
		if _, _, err := endpointParts(cfg); err != nil {
			policy.Reason = "The saved proxy configuration is invalid"
			return policy
		}
	}
	return policy
}

// CaptureGlobal snapshots the committed application network mode into a caller-owned transport.
// Direct mode intentionally bypasses proxies; system mode follows the environment; custom mode
// requires its configured credentials and never degrades to direct on credential failure.
func (m *Manager) CaptureGlobal(ctx context.Context) (*http.Transport, uint64, error) {
	if err := m.WaitReady(ctx); err != nil {
		return nil, m.PolicyRevision(), err
	}
	m.mu.RLock()
	cfg, password, revision, closed := m.config, m.password, m.revision, m.closed
	m.mu.RUnlock()
	if closed {
		return nil, revision, errors.New("network settings manager is closed")
	}
	if cfg.Mode != "direct" && cfg.Mode != "system" && cfg.Mode != "custom" {
		return nil, revision, errors.New("network mode is unavailable")
	}
	transport, ok := m.makeTransport(cfg, password).(*http.Transport)
	if !ok {
		return nil, revision, errors.New("network credentials are unavailable")
	}
	return transport, revision, nil
}

// CaptureProxy returns a caller-owned transport that never falls back to direct connections.
func (m *Manager) CaptureProxy(ctx context.Context, recipients []string) (*http.Transport, uint64, error) {
	status := m.ProxyStatus(recipients)
	if status.Reason != "" {
		return nil, status.Revision, errors.New(status.Reason)
	}
	if err := m.WaitReady(ctx); err != nil {
		return nil, status.Revision, err
	}
	m.mu.RLock()
	cfg, password, revision, closed := m.config, m.password, m.revision, m.closed
	m.mu.RUnlock()
	if closed {
		return nil, revision, errors.New("network settings manager is closed")
	}
	if revision != status.Revision {
		return nil, revision, errors.New("network policy changed; retry the operation")
	}
	configured, ok := m.makeTransport(cfg, password).(*http.Transport)
	if !ok {
		return nil, revision, errors.New("proxy credentials are unavailable")
	}
	t := configured
	allowed := make(map[string]*url.URL, len(recipients))
	for _, recipient := range recipients {
		u, _ := url.Parse("https://" + recipient)
		host := strings.ToLower(u.Hostname())
		if cfg.Mode == "system" {
			proxy, err := http.ProxyFromEnvironment(&http.Request{URL: u})
			if err != nil || proxy == nil {
				t.CloseIdleConnections()
				return nil, revision, errors.New("no applicable environment proxy")
			}
			allowed[host] = proxy
		} else if cfg.Mode == "custom" && !strings.HasPrefix(strings.ToLower(cfg.URL), "socks5") {
			proxy, err := url.Parse(cfg.URL)
			if err != nil {
				t.CloseIdleConnections()
				return nil, revision, errors.New("saved proxy configuration is invalid")
			}
			if cfg.Username != "" {
				proxy.User = url.UserPassword(cfg.Username, password)
			}
			allowed[host] = proxy
		} else {
			allowed[host] = nil
		}
	}
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		if r.URL.Scheme != "https" {
			return nil, errors.New("captured proxy route only allows HTTPS requests")
		}
		host := strings.ToLower(r.URL.Hostname())
		proxy, ok := allowed[host]
		if !ok || bypass(host) {
			return nil, errors.New("recipient is not allowed by the captured proxy route")
		}
		if proxy == nil {
			return nil, errors.New("proxy route is unavailable")
		}
		return proxy, nil
	}
	if cfg.Mode == "custom" && strings.HasPrefix(strings.ToLower(cfg.URL), "socks5") {
		t.Proxy = nil
		proxyURL, _ := url.Parse(cfg.URL)
		if proxyURL.Port() == "" {
			proxyURL.Host = net.JoinHostPort(proxyURL.Hostname(), "1080")
		}
		t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(address)
			_, allowedRecipient := allowed[strings.ToLower(host)]
			if err != nil || !allowedRecipient || bypass(host) {
				return nil, errors.New("recipient is not allowed by the captured proxy route")
			}
			return dialSOCKS(ctx, proxyURL.Host, address, cfg.Username, password,
				strings.EqualFold(proxyURL.Scheme, "socks5h"), true)
		}
	}
	m.mu.RLock()
	unchanged := !m.closed && m.revision == revision
	m.mu.RUnlock()
	if !unchanged {
		t.CloseIdleConnections()
		return nil, revision, errors.New("network policy changed; retry the operation")
	}
	return t, revision, nil
}

func New(store preferences.Values, secrets *secretstorage.Manager) (*Manager, error) {
	if secrets == nil {
		return nil, errors.New("network settings require shared secret storage")
	}
	m, err := newManager(store, sharedSecretStore{manager: secrets})
	if m != nil {
		m.shared = secrets
	}
	return m, err
}

func newManager(store preferences.Values, secrets secretStore) (*Manager, error) {
	m := &Manager{
		config: Config{Mode: "system"}, secrets: secrets,
		ready: make(chan struct{}), wake: make(chan struct{}),
		subscribers: make(map[chan struct{}]struct{}),
	}
	m.dynamic = &dynamicTransport{}
	m.dynamic.load = m.loadSavedCredentials
	m.client = &http.Client{Transport: &redactingTransport{base: m.dynamic}}
	m.dynamic.set(unavailableTransport{})
	if store == nil {
		return m, errors.New("network settings require a preference store")
	}
	m.store = store
	values, err := store.Read()
	if err != nil {
		return m, err
	}
	if raw := values[preferenceKey]; len(raw) > 0 {
		if err = json.Unmarshal(raw, &m.config); err != nil {
			m.config = Config{Mode: "custom"}
			return m, errors.New("invalid stored network settings")
		}
	}
	if err = validate(m.config); err != nil {
		m.config = Config{Mode: "custom"}
		return m, fmt.Errorf("invalid stored network settings: %w", err)
	}
	m.secretID = ""
	if raw := values[secretRefKey]; len(raw) != 0 {
		if err = json.Unmarshal(raw, &m.secretID); err != nil {
			return m, errors.New("invalid saved credential reference")
		}
	}
	if m.config.Mode == "custom" && m.config.Username != "" &&
		!strings.HasPrefix(m.secretID, credentialPrefix(m.config)) {
		return m, errors.New("saved proxy credentials do not match this proxy; re-enter the password")
	}
	m.dynamic.set(m.makeTransport(m.config, m.password))
	return m, nil
}

func validate(c Config) error {
	switch c.Mode {
	case "system", "direct", "custom":
	default:
		return errors.New("unknown proxy mode")
	}
	if c.URL == "" {
		if c.Username != "" {
			return errors.New("username requires a saved proxy profile")
		}
		if c.Mode == "custom" {
			return errors.New("proxy URL is required")
		}
		return nil
	}
	if _, _, err := endpointParts(c); err != nil {
		return err
	}
	return nil
}

func endpointParts(c Config) (Endpoint, string, error) {
	u, err := url.Parse(c.URL)
	if err != nil || c.URL == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" ||
		(u.Path != "" && u.Path != "/") {
		return Endpoint{}, "url", errors.New("invalid proxy URL; credentials must use separate fields")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return Endpoint{}, "protocol", errors.New("unsupported proxy scheme")
	}
	host := u.Hostname()
	if err := validateEndpointHost(host); err != nil {
		return Endpoint{}, "host", err
	}
	if port := u.Port(); port != "" {
		n, portErr := strconv.Atoi(port)
		if portErr != nil || n < 1 || n > 65535 {
			return Endpoint{}, "port", errors.New("proxy port must be between 1 and 65535")
		}
	}
	return ParseEndpoint(c), "", nil
}

func validateEndpointHost(host string) error {
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\?#@[]") {
		return errors.New("invalid proxy host")
	}
	if strings.Contains(host, ":") {
		if _, err := netip.ParseAddr(host); err != nil {
			return errors.New("invalid proxy IPv6 host")
		}
	}
	return nil
}

// Endpoint is the typed, credential-free address of a retained custom proxy.
type Endpoint struct {
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     string `json:"port"`
}

// ParseEndpoint extracts the supported endpoint from a retained profile.
func ParseEndpoint(c Config) Endpoint {
	u, err := url.Parse(c.URL)
	if err != nil || c.URL == "" || u.Hostname() == "" || u.User != nil {
		return Endpoint{}
	}
	return Endpoint{Protocol: strings.ToLower(u.Scheme), Host: u.Hostname(), Port: u.Port()}
}

// Config constructs a complete retained profile and returns the invalid field on failure.

func (e Endpoint) Config(mode, username string) (Config, string, error) {
	c := Config{Mode: mode, Username: username}
	protocol := strings.ToLower(e.Protocol)
	switch protocol {
	case "http", "https", "socks5", "socks5h":
	default:
		if e.Protocol != "" {
			return Config{}, "protocol", fmt.Errorf("%w: unsupported proxy protocol", ErrValidation)
		}
		if mode != "custom" && e.Host == "" && e.Port == "" {
			return c, "", nil
		}
		return Config{}, "protocol", fmt.Errorf("%w: proxy protocol is required", ErrValidation)
	}
	host := normalizeEndpointHost(e.Host)
	if err := validateEndpointHost(host); err != nil {
		return Config{}, "host", fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}
	if e.Port != "" {
		port, err := strconv.Atoi(e.Port)
		if err != nil || port < 1 || port > 65535 {
			return Config{}, "port", fmt.Errorf("%w: proxy port must be between 1 and 65535", ErrValidation)
		}
	}
	if e.Port != "" {
		host = net.JoinHostPort(host, e.Port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	c.URL = (&url.URL{Scheme: protocol, Host: host}).String()
	if err := validate(c); err != nil {
		_, field, _ := endpointParts(c)
		return Config{}, field, fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}
	return c, "", nil
}

func normalizeEndpointHost(host string) string {
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		inner := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		if _, err := netip.ParseAddr(inner); err == nil {
			return inner
		}
	}
	return host
}

// ValidateDraft checks local input without accessing Secret Service or changing saved settings.
// The returned field identifies the editor that can correct the error.
func (m *Manager) ValidateDraft(c Config, password string, clear bool) (string, error) {
	if err := validate(c); err != nil {
		field := "url"
		if c.Mode != "system" && c.Mode != "direct" && c.Mode != "custom" {
			field = "mode"
		}
		if c.URL != "" {
			_, invalidField, _ := endpointParts(c)
			if invalidField != "" {
				field = invalidField
			}
		}
		return field, fmt.Errorf("%w: %s", ErrValidation, err.Error())
	}
	if clear && c.Username != "" {
		return "username", fmt.Errorf("%w: username must be empty when removing credentials", ErrValidation)
	}
	m.mu.RLock()
	sameProfile := credentialID(m.config) == credentialID(c)
	canReuse := strings.HasPrefix(m.secretID, credentialPrefix(c)) && sameProfile
	retainingInactive := c.Mode != "custom" && sameProfile && !clear
	m.mu.RUnlock()
	if c.Username != "" && password == "" && !canReuse && !retainingInactive {
		return "password", fmt.Errorf("%w: a password is required for this proxy", ErrValidation)
	}
	return "", nil
}
func credentialID(c Config) string      { return c.URL + "\x00" + c.Username }
func (m *Manager) Client() *http.Client { return m.client }

// ModeSnapshot returns only the committed application network mode, without probing services.
func (m *Manager) ModeSnapshot() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Mode
}

// SubscribeConfig reports committed network changes without triggering I/O.
func (m *Manager) SubscribeConfig() (<-chan struct{}, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changes := make(chan struct{}, 1)
	if m.closed {
		close(changes)
	} else {
		m.subscribers[changes] = struct{}{}
	}
	return changes, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.subscribers[changes]; ok {
			delete(m.subscribers, changes)
			close(changes)
		}
	}
}

// WaitReady defers a request until active proxy credentials are cached or access was attempted.
func (m *Manager) WaitReady(ctx context.Context) error {
	for {
		m.mu.RLock()
		if m.closed {
			m.mu.RUnlock()
			return errors.New("network settings manager is closed")
		}
		if m.config.Mode != "custom" || m.config.Username == "" || m.password != "" {
			m.mu.RUnlock()
			return nil
		}
		shared, wake := m.shared, m.wake
		m.mu.RUnlock()
		if shared == nil {
			return errors.New("proxy credentials are unavailable")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
			continue
		case <-shared.Ready():
		}
		if err := shared.WaitReady(ctx); err != nil {
			if errors.Is(err, secretstorage.ErrUnavailable) || errors.Is(err, secretstorage.ErrCollection) ||
				errors.Is(err, secretstorage.ErrLocked) || errors.Is(err, secretstorage.ErrCancelled) {
				return err
			}
			if errors.Is(err, secretstorage.ErrMissing) {
				return errors.New("proxy credentials are missing; re-enter the password in Settings")
			}
			return errors.New("proxy credentials are unavailable; unlock Secret Service or retry in Settings")
		}
		return m.loadSavedCredentials(ctx)
	}
}

func (m *Manager) Close() {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.closed = true
		close(m.wake)
	}
	for ch := range m.subscribers {
		delete(m.subscribers, ch)
		close(ch)
	}
	m.password = ""
	if m.dynamic != nil {
		m.dynamic.close()
	}
}

func (m *Manager) loadSavedCredentials(ctx context.Context) error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.RLock()
	c, id, password, closed := m.config, m.secretID, m.password, m.closed
	m.mu.RUnlock()
	if closed {
		return errors.New("network settings manager is closed")
	}
	if c.Mode != "custom" || c.Username == "" {
		return nil
	}
	if !strings.HasPrefix(id, credentialPrefix(c)) {
		return errors.New("proxy credentials unavailable")
	}
	if password != "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	p, ok, err := m.secrets.Get(ctx, id)
	if err != nil || !ok || p == "" {
		m.mu.Lock()
		m.password = ""
		m.dynamic.set(unavailableTransport{})
		m.mu.Unlock()
		return errors.New("proxy credentials unavailable")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.secretID != id || credentialID(m.config) != credentialID(c) {
		return errors.New("proxy credentials changed")
	}
	if password != p {
		m.password = p
		m.dynamic.set(m.makeTransport(m.config, p))
	}
	return nil
}

func (m *Manager) State(ctx context.Context) (s State, err error) {
	m.mu.RLock()
	c, id, warning, password := m.config, m.secretID, m.warning, m.password
	m.mu.RUnlock()
	s = State{Config: c}
	defer func() {
		if warning != "" {
			if s.Warning != "" {
				s.Warning += " "
			}
			s.Warning += warning
		}
	}()
	if c.Username != "" && strings.HasPrefix(id, credentialPrefix(c)) && password != "" {
		s.AuthAvailable = true
		s.HasPassword = true
		return s, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	avail, locked, e := m.secrets.Probe(ctx)
	if e != nil || !avail {
		s.Warning = secretstorage.ErrUnavailable.Error()
		if errors.Is(e, secretstorage.ErrCollection) {
			s.Warning = secretstorage.ErrCollection.Error()
		}
		return s, nil
	}
	if locked {
		s.Warning = secretstorage.ErrLocked.Error()
		return s, nil
	}
	s.AuthAvailable = true
	if c.Username == "" {
		return s, nil
	}
	if !strings.HasPrefix(id, credentialPrefix(c)) {
		s.Warning = "Saved proxy credentials are missing. Enter the password again."
		return s, nil
	}
	var p string
	var ok bool
	if c.Mode == "custom" || m.shared == nil {
		p, ok, e = m.secrets.Get(ctx, id)
	} else {
		p, ok, e = m.shared.GetUncached(ctx, id)
	}
	if e != nil {
		s.AuthAvailable = false
		s.Warning = secretstorage.ErrUnavailable.Error()
		if errors.Is(e, secretstorage.ErrCollection) {
			s.Warning = secretstorage.ErrCollection.Error()
		}
		if errors.Is(e, secretstorage.ErrLocked) {
			s.Warning = secretstorage.ErrLocked.Error()
		}
		if errors.Is(e, secretstorage.ErrMissing) {
			s.Warning = "Saved proxy credentials are missing. Enter the password again."
		}
		return s, nil
	}
	s.HasPassword = ok && p != ""
	if s.HasPassword {
		m.saveMu.Lock()
		m.mu.Lock()
		if !m.closed && m.config.Mode == "custom" && m.secretID == id &&
			credentialID(m.config) == credentialID(c) && m.password != p {
			m.password = p
			m.dynamic.set(m.makeTransport(m.config, p))
		}
		m.mu.Unlock()
		m.saveMu.Unlock()
	}
	if !s.HasPassword {
		s.Warning = "Saved proxy credentials are missing. Enter the password again."
	}
	return s, nil
}

func (m *Manager) Save(ctx context.Context, c Config, password string, clear bool) error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	if _, err := m.ValidateDraft(c, password, clear); err != nil {
		return err
	}
	m.mu.RLock()
	oldID, oldPass, oldC := m.secretID, m.password, m.config
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return errors.New("network settings manager is closed")
	}
	id := ""
	next := ""
	staged := false
	if c.Mode != "custom" && !clear && password == "" && credentialID(oldC) == credentialID(c) {
		id, next = oldID, oldPass
	} else if c.Username != "" {
		if password != "" {
			var e error
			id, e = newSecretRef(c)
			if e != nil {
				return errors.New("could not update Secret Service credentials")
			}
			next, staged = password, true
		} else if strings.HasPrefix(oldID, credentialPrefix(c)) && credentialID(oldC) == credentialID(c) {
			id, next = oldID, oldPass
			if next == "" {
				var p string
				var ok bool
				var e error
				if m.shared != nil {
					readSaved := func() {
						readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
						p, ok, e = m.shared.Get(readCtx, id)
						cancel()
					}
					readSaved()
					if errors.Is(e, secretstorage.ErrLocked) {
						e = m.shared.Unlock(ctx)
						if e == nil {
							readSaved()
						}
					}
				} else {
					readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
					p, ok, e = m.secrets.Get(readCtx, id)
					cancel()
				}
				if errors.Is(e, secretstorage.ErrMissing) {
					return errors.New("saved proxy credentials are missing; enter the password again")
				}
				if errors.Is(e, secretstorage.ErrUnavailable) || errors.Is(e, secretstorage.ErrCollection) ||
					errors.Is(e, secretstorage.ErrLocked) || errors.Is(e, secretstorage.ErrCancelled) {
					return e
				}
				if e != nil {
					return errors.New("saved proxy credentials are unavailable; check Secret Service access")
				}
				if !ok {
					return errors.New("saved proxy credentials are missing; enter the password again")
				}
				next = p
			}
		} else {
			return fmt.Errorf("%w: a password is required for this proxy", ErrValidation)
		}
	}
	prepared := m.makeTransport(c, next)
	raw, e := json.Marshal(c)
	if e != nil {
		return e
	}
	change := func(v map[string]json.RawMessage) error {
		var merged map[string]json.RawMessage
		if len(v[preferenceKey]) != 0 {
			_ = json.Unmarshal(v[preferenceKey], &merged)
		}
		if merged == nil {
			merged = make(map[string]json.RawMessage)
		}
		var known map[string]json.RawMessage
		if err := json.Unmarshal(raw, &known); err != nil {
			return err
		}
		for key, value := range known {
			merged[key] = value
		}
		updated, err := json.Marshal(merged)
		if err != nil {
			return err
		}
		v[preferenceKey] = updated
		if id == "" {
			delete(v, secretRefKey)
		} else {
			v[secretRefKey], _ = json.Marshal(id)
		}
		return nil
	}
	var remove []string
	if oldID != "" && oldID != id {
		remove = append(remove, oldID)
	}
	if m.shared != nil {
		secret := ""
		if staged {
			secret = password
		}
		record := secretstorage.Record{
			Label:      "runix proxy credentials",
			Attributes: map[string]string{"endpoint": c.URL, "username": c.Username},
		}
		e = m.shared.Commit(ctx, id, record, secret, remove, change)
	} else {
		if staged {
			e = m.secrets.Put(ctx, id, c.URL, c.Username, password)
		}
		if e == nil {
			e = m.store.Update(change)
		}
	}
	if e != nil {
		if m.shared == nil && staged {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = m.secrets.Delete(cleanup, id)
			cancel()
		}
		return e
	}
	savedPassword := next
	if c.Mode != "custom" {
		savedPassword = ""
	}
	m.mu.Lock()
	if oldC != c || oldPass != savedPassword {
		m.revision++
	}
	m.config = c
	close(m.wake)
	m.wake = make(chan struct{})
	m.secretID = id
	m.password = savedPassword
	m.warning = ""
	m.dynamic.set(prepared)
	for ch := range m.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	m.mu.Unlock()
	if id != "" && m.shared != nil {
		if c.Mode == "custom" && savedPassword != "" {
			m.shared.Cache(id, savedPassword)
		} else {
			m.shared.Forget(id)
		}
	}
	if m.shared == nil && oldID != "" && oldID != id {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cleanupErr := m.secrets.Delete(cleanup, oldID)
		cancel()
		if cleanupErr != nil {
			m.mu.Lock()
			m.warning = "Proxy settings were saved, but old credentials could not be removed. " +
				"Remove the old runix proxy entry in your keyring."
			m.mu.Unlock()
		}
	}
	return nil
}

func credentialPrefix(c Config) string {
	digest := sha256.Sum256([]byte(credentialID(c)))
	return "runix-proxy-" + hex.EncodeToString(digest[:]) + "-"
}

func newSecretRef(c Config) (string, error) {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return credentialPrefix(c) + hex.EncodeToString(b), nil
}
