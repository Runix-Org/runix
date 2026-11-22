package networksettings

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"runix/internal/preferences"
)

const (
	preferenceKey     = "network"
	secretRefKey      = "network_secret_ref"
	secretBus         = "org.freedesktop.secrets"
	servicePath       = dbus.ObjectPath("/org/freedesktop/secrets")
	serviceIface      = "org.freedesktop.Secret.Service"
	defaultCollection = dbus.ObjectPath("/org/freedesktop/secrets/aliases/default")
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
	saveMu   sync.Mutex
	mu       sync.RWMutex
	store    *preferences.Store
	config   Config
	secretID string
	password string
	client   *http.Client
	dynamic  *dynamicTransport
	secrets  secretStore
	closed   bool
	warning  string
}

func New(store *preferences.Store) (*Manager, error) { return newManager(store, dbusSecrets{}) }
func newManager(store *preferences.Store, secrets secretStore) (*Manager, error) {
	m := &Manager{config: Config{Mode: "system"}, secrets: secrets}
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
func (m *Manager) Close() {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.password = ""
	if m.dynamic != nil {
		m.dynamic.close()
	}
}

type dynamicTransport struct {
	current atomic.Pointer[policyTransport]
	loadMu  sync.Mutex
	load    func(context.Context) error
}
type policyTransport struct{ rt http.RoundTripper }

func (d *dynamicTransport) set(rt http.RoundTripper) {
	old := d.current.Swap(&policyTransport{rt: rt})
	if old != nil {
		old.close()
	}
}

func (d *dynamicTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if d.load != nil {
		d.loadMu.Lock()
		err := d.load(r.Context())
		d.loadMu.Unlock()
		if err != nil {
			return nil, errors.New("proxy credentials unavailable")
		}
	}
	p := d.current.Load()
	if p == nil {
		return nil, errors.New("proxy policy unavailable")
	}
	return p.rt.RoundTrip(r)
}

func (p *policyTransport) close() {
	if c, ok := p.rt.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func (d *dynamicTransport) close() {
	if p := d.current.Swap(nil); p != nil {
		p.close()
	}
}

type redactingTransport struct{ base http.RoundTripper }

func (r *redactingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		return resp, errors.New("proxy request failed")
	}
	return resp, nil
}

func (m *Manager) makeTransport(c Config, password string) http.RoundTripper {
	if c.Mode == "custom" && c.Username != "" && password == "" {
		return unavailableTransport{}
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return unavailableTransport{}
	}
	t := base.Clone()
	t.Proxy = nil
	if c.Mode == "system" {
		t.Proxy = func(r *http.Request) (*url.URL, error) {
			if bypass(r.URL.Hostname()) {
				return nil, nil
			}
			return http.ProxyFromEnvironment(r)
		}
	}
	if c.Mode == "custom" {
		u, _ := url.Parse(c.URL)
		u.Scheme = strings.ToLower(u.Scheme)
		if strings.HasPrefix(u.Scheme, "socks5") {
			if u.Port() == "" {
				u.Host = net.JoinHostPort(u.Hostname(), "1080")
			}
			t.DialContext = func(ctx context.Context, n, a string) (net.Conn, error) {
				h, _, e := net.SplitHostPort(a)
				if e == nil && bypass(h) {
					return (&net.Dialer{}).DialContext(ctx, n, a)
				}
				return dialSOCKS(ctx, u.Host, a, c.Username, password, u.Scheme == "socks5h")
			}
		} else {
			if c.Username != "" {
				u.User = url.UserPassword(c.Username, password)
			}
			t.Proxy = func(r *http.Request) (*url.URL, error) {
				if bypass(r.URL.Hostname()) {
					return nil, nil
				}
				return u, nil
			}
		}
	}
	return t
}

type unavailableTransport struct{}

func (unavailableTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("proxy credentials unavailable")
}

func bypass(host string) bool {
	h := strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if percent := strings.LastIndexByte(h, '%'); percent >= 0 {
		h = h[:percent]
	}
	if strings.EqualFold(h, "localhost") || strings.HasSuffix(strings.ToLower(h), ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
			isLocalInterface(ip)
	}
	name, _ := os.Hostname()
	return strings.EqualFold(h, name)
}

func isLocalInterface(ip net.IP) bool {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		n, _, e := net.ParseCIDR(a.String())
		if e == nil && n.Equal(ip) {
			return true
		}
	}
	return false
}

func dialSOCKS(ctx context.Context, proxyAddr, target, user, pass string, remoteDNS bool) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("invalid SOCKS destination")
	}
	ip := net.ParseIP(host)
	if ip != nil && bypass(ip.String()) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", target)
	}
	if ip == nil && !remoteDNS {
		ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
		if e != nil || len(ips) == 0 {
			return nil, errors.New("proxy destination lookup failed")
		}
		ip = ips[0].IP
		if bypass(ip.String()) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), portText))
		}
	}
	c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = c.Close()
		}
	}()
	stopCancellation := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stopCancellation()
	deadline := time.Now().Add(3 * time.Second)
	if limit, hasLimit := ctx.Deadline(); hasLimit && limit.Before(deadline) {
		deadline = limit
	}
	_ = c.SetDeadline(deadline)
	methods := []byte{5, 1, 0}
	if user != "" {
		methods = []byte{5, 1, 2}
	}
	if _, err = c.Write(methods); err != nil {
		return nil, err
	}
	reply := make([]byte, 2)
	if _, err = io.ReadFull(c, reply); err != nil {
		return nil, err
	}
	if reply[0] != 5 || (user == "" && reply[1] != 0) || (user != "" && reply[1] != 2) {
		return nil, errors.New("SOCKS authentication unavailable")
	}
	if reply[1] == 2 {
		if len(user) > 255 || len(pass) > 255 {
			return nil, errors.New("SOCKS credentials too long")
		}
		b := []byte{1, byte(len(user) & 0xff)}
		b = append(b, user...)
		b = append(b, byte(len(pass)&0xff))
		b = append(b, pass...)
		if _, err = c.Write(b); err != nil {
			return nil, err
		}
		if _, err = io.ReadFull(c, reply); err != nil {
			return nil, err
		}
		if reply[0] != 1 || reply[1] != 0 {
			return nil, errors.New("SOCKS authentication failed")
		}
	}
	var req []byte
	if ip != nil {
		if v := ip.To4(); v != nil {
			req = append([]byte{5, 1, 0, 1}, v...)
		} else {
			req = append([]byte{5, 1, 0, 4}, ip.To16()...)
		}
	} else if remoteDNS {
		if len(host) > 255 {
			return nil, errors.New("SOCKS destination too long")
		}
		req = append([]byte{5, 1, 0, 3, byte(len(host) & 0xff)}, host...)
	}
	req = append(req, byte(port>>8), byte(port&0xff))
	if _, err = c.Write(req); err != nil {
		return nil, err
	}
	h := make([]byte, 4)
	if _, err = io.ReadFull(c, h); err != nil {
		return nil, err
	}
	if h[0] != 5 || h[1] != 0 || h[2] != 0 {
		return nil, errors.New("SOCKS connection rejected")
	}
	n := 0
	switch h[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		b := make([]byte, 1)
		if _, err = io.ReadFull(c, b); err != nil {
			return nil, err
		}
		n = int(b[0])
	default:
		return nil, errors.New("invalid SOCKS response")
	}
	if _, err = io.CopyN(io.Discard, c, int64(n+2)); err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	ok = true
	return c, nil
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
	c, id, warning := m.config, m.secretID, m.warning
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
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	avail, locked, e := m.secrets.Probe(ctx)
	if e != nil || !avail {
		s.Warning = "Secret Service unavailable; install or start GNOME Keyring or KWallet."
		return s, nil
	}
	if locked {
		s.Warning = "Secret Service is locked; unlock the existing keyring/wallet without a prompt."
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
	p, ok, e := m.secrets.Get(ctx, id)
	if e != nil {
		s.AuthAvailable = false
		s.Warning = "Secret Service is unavailable or locked; unlock the existing keyring/wallet without a prompt."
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
			writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			e = m.secrets.Put(writeCtx, id, c.URL, c.Username, password)
			cancel()
			if e != nil {
				return errors.New("could not update Secret Service credentials")
			}
			next, staged = password, true
		} else if strings.HasPrefix(oldID, credentialPrefix(c)) && credentialID(oldC) == credentialID(c) {
			id, next = oldID, oldPass
			if next == "" {
				readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
				p, ok, e := m.secrets.Get(readCtx, id)
				cancel()
				if e != nil || !ok {
					return errors.New("saved proxy credentials are unavailable; enter the password again")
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
	e = m.store.Update(func(v map[string]json.RawMessage) error {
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
		v[preferenceKey], e = json.Marshal(merged)
		if e != nil {
			return e
		}
		if id == "" {
			delete(v, secretRefKey)
		} else {
			v[secretRefKey], _ = json.Marshal(id)
		}
		return nil
	})
	if e != nil {
		if staged {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = m.secrets.Delete(ctx, id)
			cancel()
		}
		return e
	}
	m.mu.Lock()
	m.config = c
	m.secretID = id
	m.password = next
	m.warning = ""
	m.dynamic.set(prepared)
	m.mu.Unlock()
	if oldID != "" && oldID != id {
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

// dbusSecrets implements the Secret Service protocol using only bounded calls. It never invokes Prompt.
type (
	dbusSecrets struct{}
	secretValue struct {
		Session     dbus.ObjectPath
		Parameters  []byte
		Value       []byte
		ContentType string
	}
)

func (dbusSecrets) with(ctx context.Context, fn func(*dbus.Conn) error) error {
	conn, e := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if e != nil {
		return e
	}
	defer conn.Close()
	return fn(conn)
}

func (d dbusSecrets) Probe(ctx context.Context) (bool, bool, error) {
	var available, locked bool
	err := d.with(ctx, func(c *dbus.Conn) error {
		var owner string
		if e := c.BusObject().CallWithContext(ctx,
			"org.freedesktop.DBus.GetNameOwner", 0, secretBus).Store(&owner); e != nil {
			return e
		}
		available = true
		collection := defaultCollection
		if e := c.Object(secretBus, servicePath).CallWithContext(ctx,
			serviceIface+".ReadAlias", dbus.FlagNoAutoStart, "default").Store(&collection); e != nil {
			return e
		}
		if collection == "/" {
			return errors.New("secret service has no default collection")
		}
		var v dbus.Variant
		if e := c.Object(secretBus, collection).CallWithContext(ctx,
			"org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart,
			"org.freedesktop.Secret.Collection", "Locked").Store(&v); e != nil {
			return e
		}
		if e := v.Store(&locked); e != nil {
			return e
		}
		return nil
	})
	return available, locked, err
}

func (d dbusSecrets) Get(ctx context.Context, id string) (string, bool, error) {
	var password string
	var found bool
	err := d.with(ctx, func(c *dbus.Conn) error {
		items, locked, e := searchItems(ctx, c, id)
		if e != nil {
			return e
		}
		if len(locked) > 0 {
			return errors.New("secret service item is locked")
		}
		if len(items) == 0 {
			return nil
		}
		session, e := openSession(ctx, c)
		if e != nil {
			return e
		}
		var sec secretValue
		if e = c.Object(secretBus, items[0]).CallWithContext(ctx,
			"org.freedesktop.Secret.Item.GetSecret", dbus.FlagNoAutoStart, session).Store(&sec); e != nil {
			return e
		}
		password = string(sec.Value)
		found = true
		return nil
	})
	return password, found, err
}

func (d dbusSecrets) Put(ctx context.Context, id, endpoint, user, password string) error {
	return d.with(ctx, func(c *dbus.Conn) error {
		var collection dbus.ObjectPath
		if e := c.Object(secretBus, servicePath).CallWithContext(ctx,
			serviceIface+".ReadAlias", dbus.FlagNoAutoStart, "default").Store(&collection); e != nil {
			return e
		}
		if collection == "/" {
			return errors.New("secret service has no default collection")
		}
		session, e := openSession(ctx, c)
		if e != nil {
			return e
		}
		props := map[string]dbus.Variant{
			"org.freedesktop.Secret.Item.Label": dbus.MakeVariant("runix proxy credentials"),
			"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(map[string]string{
				"application": "runix", "id": id, "endpoint": endpoint, "username": user,
			}),
		}
		sec := secretValue{Session: session, Parameters: []byte{}, Value: []byte(password), ContentType: "text/plain"}
		var item, prompt dbus.ObjectPath
		if e = c.Object(secretBus, collection).CallWithContext(ctx,
			"org.freedesktop.Secret.Collection.CreateItem", dbus.FlagNoAutoStart,
			props, sec, true).Store(&item, &prompt); e != nil {
			return e
		}
		if prompt != "/" {
			return errors.New("secret service requires an interactive prompt")
		}
		return nil
	})
}

func (d dbusSecrets) Delete(ctx context.Context, id string) error {
	return d.with(ctx, func(c *dbus.Conn) error {
		items, locked, e := searchItems(ctx, c, id)
		if e != nil {
			return e
		}
		if len(locked) > 0 {
			return errors.New("secret service item is locked")
		}
		for _, p := range items {
			var prompt dbus.ObjectPath
			if e = c.Object(secretBus, p).CallWithContext(ctx,
				"org.freedesktop.Secret.Item.Delete", dbus.FlagNoAutoStart).Store(&prompt); e != nil {
				return e
			}
			if prompt != "/" {
				return errors.New("secret service requires an interactive prompt")
			}
		}
		return nil
	})
}

func openSession(ctx context.Context, c *dbus.Conn) (dbus.ObjectPath, error) {
	var output dbus.Variant
	var path dbus.ObjectPath
	e := c.Object(secretBus, servicePath).CallWithContext(ctx, serviceIface+".OpenSession",
		dbus.FlagNoAutoStart, "plain", dbus.MakeVariant("")).Store(&output, &path)
	return path, e
}

func searchItems(ctx context.Context, c *dbus.Conn, id string) ([]dbus.ObjectPath, []dbus.ObjectPath, error) {
	if id == "" {
		return nil, nil, errors.New("missing Secret Service reference")
	}
	attrs := map[string]string{"application": "runix", "id": id}
	var unlocked, locked []dbus.ObjectPath
	e := c.Object(secretBus, servicePath).CallWithContext(ctx,
		serviceIface+".SearchItems", dbus.FlagNoAutoStart, attrs).Store(&unlocked, &locked)
	return unlocked, locked, e
}
