package networksettings

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/secretstorage"
)

type settingsSuite struct{ suite.Suite }

func (s *settingsSuite) TestProxyStatusRejectsDirectAndCaptureDoesNotSend() {
	t := s.T()
	manager, err := newManager(testPreferences(t), &memorySecrets{})
	s.Require().NoError(err)
	defer manager.Close()

	s.NoError(manager.Save(t.Context(), Config{Mode: "direct"}, "", false))
	status := manager.ProxyStatus([]string{"translate.example"})
	s.Equal("direct", status.Mode)
	s.NotEmpty(status.Reason)
	transport, revision, err := manager.CaptureProxy(t.Context(), []string{"translate.example"})
	s.Nil(transport)
	s.Equal(status.Revision, revision)
	s.Error(err)
}

func (s *settingsSuite) TestNewDirectClientFailsClosedWithoutStandardTransport() {
	previous := http.DefaultTransport
	http.DefaultTransport = nil
	defer func() { http.DefaultTransport = previous }()

	client := NewDirectClient()
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, "http://target.invalid/", nil)
	s.Require().NoError(err)
	response, err := client.Do(request)
	if response != nil {
		s.NoError(response.Body.Close())
	}
	s.Require().Error(err)
	s.ErrorContains(err, "proxy credentials unavailable")
}

func TestNetworkSettingsSuite(t *testing.T) { suite.Run(t, new(settingsSuite)) }

func (s *settingsSuite) TestCaptureGlobalUsesCommittedNetworkModesAndFailsClosed() {
	t := s.T()
	manager, err := newManager(testPreferences(t), &memorySecrets{})
	s.Require().NoError(err)
	defer manager.Close()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://external.invalid/", nil)
	s.Require().NoError(err)

	s.Require().NoError(manager.Save(t.Context(), Config{Mode: "direct"}, "", false))
	direct, _, err := manager.CaptureGlobal(t.Context())
	s.Require().NoError(err)
	s.Nil(direct.Proxy)
	var directPath string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directPath = r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer origin.Close()
	originURL, err := url.Parse(origin.URL)
	s.Require().NoError(err)
	direct.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", originURL.Port()))
	}
	directClient := &http.Client{Transport: direct}
	directRequest, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"http://external.invalid:"+originURL.Port()+"/global-direct", nil)
	s.Require().NoError(err)
	directResponse, err := directClient.Do(directRequest)
	s.Require().NoError(err)
	s.Equal(http.StatusNoContent, directResponse.StatusCode)
	s.NoError(directResponse.Body.Close())
	s.Equal("/global-direct", directPath)
	direct.CloseIdleConnections()

	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer proxy.Close()
	s.Require().NoError(manager.Save(t.Context(), Config{Mode: "custom", URL: proxy.URL}, "", false))
	custom, _, err := manager.CaptureGlobal(t.Context())
	s.Require().NoError(err)
	customURL, err := custom.Proxy(request)
	s.Require().NoError(err)
	s.Equal(proxy.URL, customURL.String())
	bypassRequest := request.Clone(t.Context())
	bypassRequest.URL, err = url.Parse("https://localhost/")
	s.Require().NoError(err)
	bypassURL, err := custom.Proxy(bypassRequest)
	s.NoError(err)
	s.Nil(bypassURL, "the committed local bypass policy must remain active")
	custom.CloseIdleConnections()

	s.Require().NoError(manager.Save(t.Context(),
		Config{Mode: "custom", URL: proxy.URL, Username: "user"}, "password", false))
	manager.mu.Lock()
	manager.password = ""
	manager.mu.Unlock()
	unavailable, _, err := manager.CaptureGlobal(t.Context())
	s.Nil(unavailable)
	s.Error(err, "missing credentials must not silently become a direct transport")
}

func TestCaptureGlobalSystemProxyIsCaptured(t *testing.T) {
	const childKey = "RUNIX_CAPTURE_GLOBAL_SYSTEM_PROXY_CHILD"
	if os.Getenv(childKey) == "1" {
		var proxyTarget string
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			proxyTarget = r.URL.Host
			w.WriteHeader(http.StatusNoContent)
		}))
		defer proxy.Close()
		t.Setenv("HTTPS_PROXY", proxy.URL)
		t.Setenv("https_proxy", proxy.URL)
		t.Setenv("HTTP_PROXY", proxy.URL)
		t.Setenv("http_proxy", proxy.URL)
		t.Setenv("NO_PROXY", "")
		t.Setenv("no_proxy", "")
		manager, err := newManager(testPreferences(t), &memorySecrets{})
		if err != nil {
			t.Fatal(err)
		}
		defer manager.Close()
		if saveErr := manager.Save(t.Context(), Config{Mode: "system"}, "", false); saveErr != nil {
			t.Fatal(saveErr)
		}
		transport, _, err := manager.CaptureGlobal(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer transport.CloseIdleConnections()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://external.invalid/", nil)
		if err != nil {
			t.Fatal(err)
		}
		captured, err := transport.Proxy(request)
		if err != nil || captured == nil || captured.String() != proxy.URL {
			t.Fatalf("captured system proxy = %v, error = %v", captured, err)
		}
		request, err = http.NewRequestWithContext(t.Context(), http.MethodGet, "http://external.invalid/system", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := (&http.Client{Transport: transport}).Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNoContent || proxyTarget != "external.invalid" {
			t.Fatalf("system proxy request status=%d target=%q", response.StatusCode, proxyTarget)
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), executable, "-test.run=^TestCaptureGlobalSystemProxyIsCaptured$")
	command.Env = append(os.Environ(), childKey+"=1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated environment proxy check failed: %v\n%s", err, output)
	}
}

func (s *settingsSuite) TestProxyPolicyRevisionTracksOnlyCommittedConfigChanges() {
	t := s.T()
	manager, err := newManager(testPreferences(t), &memorySecrets{})
	s.Require().NoError(err)
	defer manager.Close()

	initial := manager.PolicyRevision()
	s.NoError(manager.Save(t.Context(), Config{Mode: "direct"}, "", false))
	s.Equal(initial+1, manager.PolicyRevision())
	s.NoError(manager.Save(t.Context(), Config{Mode: "direct"}, "", false))
	s.Equal(initial+1, manager.PolicyRevision())
}

func (s *settingsSuite) TestLocalSecretSaveReplaceFailureAndClearAreAtomic() {
	base := testPreferences(s.T())
	mode, err := json.Marshal(secretstorage.Local)
	s.Require().NoError(err)
	s.Require().NoError(base.Update(func(values map[string]json.RawMessage) error {
		values["secret_storage_mode"] = mode
		return nil
	}))
	store := &failNextValues{Values: base}
	secrets, err := secretstorage.New(store)
	s.Require().NoError(err)
	manager, err := New(store, secrets)
	s.Require().NoError(err)
	defer secrets.Close()
	defer manager.Close()
	config := Config{Mode: "custom", URL: "http://proxy.example:8080", Username: "alice"}
	const first = "first-private-password"
	const replacement = "replacement-private-password"
	s.Require().NoError(manager.Save(s.T().Context(), config, first, false))
	values, err := store.Read()
	s.Require().NoError(err)
	var firstID string
	s.Require().NoError(json.Unmarshal(values[secretRefKey], &firstID))
	var localSecrets map[string]string
	s.Require().NoError(json.Unmarshal(values["secret_values"], &localSecrets))
	s.Equal(first, localSecrets[firstID])
	s.NotContains(string(values[preferenceKey]), first)

	store.failNext = true
	s.Error(manager.Save(s.T().Context(), config, replacement, false))
	values, err = store.Read()
	s.Require().NoError(err)
	var afterFailureID string
	s.Require().NoError(json.Unmarshal(values[secretRefKey], &afterFailureID))
	s.Equal(firstID, afterFailureID)
	s.Require().NoError(json.Unmarshal(values["secret_values"], &localSecrets))
	s.Equal(first, localSecrets[firstID])
	s.NotContains(string(values[preferenceKey]), replacement)
	direct := Config{Mode: "direct"}
	store.failNext = true
	s.Error(manager.Save(s.T().Context(), direct, "", true))
	values, err = store.Read()
	s.Require().NoError(err)
	var afterClearFailureID string
	s.Require().NoError(json.Unmarshal(values[secretRefKey], &afterClearFailureID))
	s.Equal(firstID, afterClearFailureID)
	s.Require().NoError(json.Unmarshal(values["secret_values"], &localSecrets))
	s.Equal(first, localSecrets[firstID])
	var retained Config
	s.Require().NoError(json.Unmarshal(values[preferenceKey], &retained))
	s.Equal(config, retained)

	s.Require().NoError(manager.Save(s.T().Context(), direct, "", true))

	values, err = store.Read()
	s.Require().NoError(err)
	s.NotContains(values, secretRefKey)
	s.NotContains(values, "secret_values")
	s.NotContains(values, "secret_records")
}

func (s *settingsSuite) TestNewDirectClientBypassesCommittedProxy() {
	proxyMethods := make(chan string, 2)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyMethods <- r.Method
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	store := testPreferences(s.T())
	m, err := newManager(store, &memorySecrets{})
	s.Require().NoError(err)
	defer m.Close()
	s.Require().NoError(m.Save(s.T().Context(), Config{Mode: "custom", URL: proxy.URL}, "", false))

	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Equal("/direct", r.URL.Path)
		s.Empty(r.Header.Get("Proxy-Authorization"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer origin.Close()
	originURL, err := url.Parse(origin.URL)
	s.Require().NoError(err)
	direct := NewDirectClient()
	defer direct.CloseIdleConnections()
	transport, ok := direct.Transport.(*http.Transport)
	s.Require().True(ok)
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "example.com"}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		_, port, splitErr := net.SplitHostPort(address)
		if splitErr != nil {
			return nil, splitErr
		}
		if port != originURL.Port() {
			return nil, fmt.Errorf("unexpected dial target port %s", port)
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	}
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet,
		"https://example.com:"+originURL.Port()+"/direct", nil)
	s.Require().NoError(err)
	response, err := direct.Do(request)
	s.Require().NoError(err)
	s.Equal(http.StatusNoContent, response.StatusCode)
	s.NoError(response.Body.Close())
	s.Empty(proxyMethods)

	status, err := proxyRequest(s, m.Client(), "http://external.invalid/path")
	s.Require().NoError(err)
	s.Equal(http.StatusNoContent, status)
	s.Equal(http.MethodGet, <-proxyMethods)
}

func (s *settingsSuite) TestNewDirectClientBypassesEnvironmentProxy() {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	serverURL, err := url.Parse(server.URL)
	s.Require().NoError(err)

	proxySeen := false
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxySeen = true
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	for _, key := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		s.T().Setenv(key, proxy.URL)
	}
	for _, key := range []string{"NO_PROXY", "no_proxy"} {
		s.T().Setenv(key, "")
	}

	client := NewDirectClient()
	defer client.CloseIdleConnections()
	transport, ok := client.Transport.(*http.Transport)
	s.Require().True(ok)
	s.Nil(transport.Proxy)
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		_, port, splitErr := net.SplitHostPort(address)
		if splitErr != nil {
			return nil, splitErr
		}
		if port != serverURL.Port() {
			return nil, fmt.Errorf("unexpected dial target port %s", port)
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	}
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet,
		"http://target.invalid:"+serverURL.Port()+"/direct", nil)
	s.Require().NoError(err)
	response, err := client.Do(request)
	s.Require().NoError(err)
	s.Equal(http.StatusNoContent, response.StatusCode)
	s.NoError(response.Body.Close())
	s.False(proxySeen)
	transport.CloseIdleConnections()
}

func (s *settingsSuite) TestValidationAndLocalBypass() {
	for _, c := range []Config{
		{Mode: "system"},
		{Mode: "direct"},
		{Mode: "custom", URL: "socks5h://proxy.example:1080", Username: "alice"},
		{Mode: "custom", URL: "https://proxy.example:8443"},
	} {
		s.NoError(validate(c))
	}
	for _, c := range []Config{
		{Mode: "bad"},
		// The URL deliberately contains fake credentials to exercise rejection.
		{Mode: "custom", URL: "http://alice:secret@example.test"}, //nolint:gosec // Invalid input, not a real password.
		{Mode: "custom", URL: "ftp://example.test"},
		{Mode: "direct", Username: "alice"},
	} {
		s.Error(validate(c))
	}
	for _, h := range []string{"localhost", "a.localhost", "127.0.0.1", "10.0.0.1", "169.254.1.1", "::1", "fc00::1"} {
		s.True(bypass(h), h)
	}
	s.False(bypass("host.invalid"))
}

func (s *settingsSuite) TestInvalidSaveLeavesPolicyUnchangedAndIdentifiesFormFeedback() {
	manager, err := newManager(testPreferences(s.T()), &memorySecrets{})
	s.Require().NoError(err)
	defer manager.Close()
	for _, config := range []Config{
		{Mode: "custom", URL: "ftp://proxy.invalid"},
		{Mode: "custom", URL: "http://proxy.invalid", Username: "alice"},
	} {
		s.ErrorIs(manager.Save(s.T().Context(), config, "", false), ErrValidation)
		s.Equal("system", manager.config.Mode)
	}
}

func (s *settingsSuite) TestDraftValidationReusesSavedCredentialsWithoutReadingSecrets() {
	secrets := &memorySecrets{}
	manager, err := newManager(testPreferences(s.T()), secrets)
	s.Require().NoError(err)
	defer manager.Close()
	config := Config{Mode: "custom", URL: "http://proxy.invalid:3128", Username: "alice"}
	field, err := manager.ValidateDraft(config, "", false)
	s.Equal("password", field)
	s.ErrorIs(err, ErrValidation)
	credentialURL := url.URL{Scheme: "http", Host: "host", User: url.UserPassword("user", "private")}
	field, err = manager.ValidateDraft(Config{Mode: "custom", URL: credentialURL.String()}, "", false)
	s.Equal("url", field)
	s.ErrorIs(err, ErrValidation)
	s.NotContains(err.Error(), "private")
	s.Require().NoError(manager.Save(s.T().Context(), config, "private-draft-password", false))
	secrets.unavailable = true
	field, err = manager.ValidateDraft(config, "", false)
	s.Empty(field)
	s.NoError(err)
	changed := config
	changed.URL = "http://other.invalid:3128"
	field, err = manager.ValidateDraft(changed, "", false)
	s.Equal("password", field)
	s.ErrorIs(err, ErrValidation)
	field, err = manager.ValidateDraft(changed, "replacement-password", false)
	s.Empty(field)
	s.NoError(err)
	s.Equal(config, manager.config)
}

func (s *settingsSuite) TestStableClientUsesCommittedPolicy() {
	seen := make(chan string, 2)
	proxyServer := func(label string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen <- label + " " + r.URL.Host + r.URL.Path
			w.WriteHeader(http.StatusNoContent)
		}))
	}
	p1, p2 := proxyServer("one"), proxyServer("two")
	defer p1.Close()
	defer p2.Close()
	store := testPreferences(s.T())
	secrets := &memorySecrets{}
	m, err := newManager(store, secrets)
	s.Require().NoError(err)
	defer m.Close()
	client := m.Client()
	setProxy := func(address string) {
		s.Require().NoError(m.Save(context.Background(), Config{Mode: "custom", URL: address}, "", false))
	}
	setProxy(p1.URL)
	doRequest(s, client)
	s.Equal("one target.invalid/path", <-seen)
	setProxy(p2.URL)
	s.Same(client, m.Client())
	doRequest(s, client)
	s.Equal("two target.invalid/path", <-seen)
}

func proxyRequest(s *settingsSuite, client *http.Client, address string) (int, error) {
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, address, nil)
	if err != nil {
		return 0, err
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	_ = response.Body.Close()
	return response.StatusCode, nil
}

func doRequest(s *settingsSuite, c *http.Client) {
	status, err := proxyRequest(s, c, "http://target.invalid/path")
	s.Require().NoError(err)
	s.Equal(http.StatusNoContent, status)
}

func (s *settingsSuite) TestCredentialsPersistByReferenceAndAreNeverInPreferences() {
	store := testPreferences(s.T())
	secrets := &memorySecrets{}
	m, e := newManager(store, secrets)
	s.Require().NoError(e)
	c := Config{Mode: "custom", URL: "http://proxy.invalid:3128", Username: "alice"}
	s.NoError(m.Save(context.Background(), c, "private-test-password", false))
	id := m.secretID
	s.NotEmpty(id)
	values, e := store.Read()
	s.NoError(e)
	s.NotContains(string(values[preferenceKey]), "private-test-password")
	s.NotContains(string(values[secretRefKey]), "private-test-password")
	m.Close()
	restored, e := newManager(store, secrets)
	s.Require().NoError(e)
	defer restored.Close()
	s.Empty(restored.password)
	st, e := restored.State(context.Background())
	s.NoError(e)
	s.Equal("private-test-password", restored.password)
	s.True(st.AuthAvailable)
	s.True(st.HasPassword)
}

func (s *settingsSuite) TestConfigWriteFailureRollsBackStagedSecret() {
	database := testPreferences(s.T())
	store := failingValues{Values: database}
	secrets := &memorySecrets{}
	m, e := newManager(store, secrets)
	s.Require().NoError(e)
	defer m.Close()
	err := m.Save(context.Background(),
		Config{Mode: "custom", URL: "http://proxy.invalid:3128", Username: "alice"}, "never-persist-this", false)
	s.Error(err)
	s.Empty(secrets.values)
	s.Equal("system", m.config.Mode)
	values, readErr := database.Read()
	s.Require().NoError(readErr)
	s.Empty(values)
}

func (s *settingsSuite) TestInvalidPersistedConfigReturnsFailClosedManager() {
	store := testPreferences(s.T())
	s.NoError(store.Update(func(v map[string]json.RawMessage) error {
		v[preferenceKey] = json.RawMessage(`{"mode":"custom","url":"http://u:p@bad.invalid"}`)
		return nil
	}))
	m, e := newManager(store, &memorySecrets{})
	s.Error(e)
	s.NotNil(m)
	s.NotNil(m.Client())
	_, e = proxyRequest(s, m.Client(), "http://target.invalid")
	s.Error(e)
	s.NotContains(fmt.Sprint(e), "p@bad")
}

func (s *settingsSuite) TestRedactionAndSecretChangeRequiresNewPassword() {
	m, e := newManager(testPreferences(s.T()), &memorySecrets{})
	s.Require().NoError(e)
	defer m.Close()
	c := Config{Mode: "custom", URL: "http://127.0.0.1:1", Username: "alice"}
	s.NoError(m.Save(context.Background(), c, "top-secret", false))
	_, e = proxyRequest(s, m.Client(), "http://target.invalid")
	s.Error(e)
	s.NotContains(e.Error(), "top-secret")
	changed := c
	changed.URL = "http://other.invalid:3128"
	s.Error(m.Save(context.Background(), changed, "", false))
	s.Equal(c, m.config)
}

func (s *settingsSuite) TestProxyURLValidationRejectsQueryAndUserinfo() {
	for _, raw := range []string{"http://u:p@host", "http://host/?secret=1", "http://host/#x"} {
		u, e := url.Parse(raw)
		s.NoError(e)
		s.Error(validate(Config{Mode: "custom", URL: u.String()}))
	}
	s.True(bypass("127.0.0.1"))
}

func (s *settingsSuite) TestCachedCredentialsRemainUsableWhenStorageRelocks() {
	seen := make(chan string, 2)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Proxy-Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	secrets := &memorySecrets{}
	m, err := newManager(testPreferences(s.T()), secrets)
	s.Require().NoError(err)
	defer m.Close()
	s.Require().NoError(m.Save(context.Background(),
		Config{Mode: "custom", URL: proxy.URL, Username: "alice"}, "private-password", false))
	doRequest(s, m.Client())
	s.NotEmpty(<-seen)
	secrets.mu.Lock()
	secrets.locked = true
	secrets.mu.Unlock()
	doRequest(s, m.Client())
	s.NotEmpty(<-seen, "a previously cached credential remains usable after relock")
}

func (s *settingsSuite) TestMissingOrMismatchedReferenceCannotReuseCredentials() {
	for _, change := range []string{"missing", "different-proxy"} {
		s.Run(change, func() {
			store := testPreferences(s.T())
			secrets := &memorySecrets{}
			m, err := newManager(store, secrets)
			s.Require().NoError(err)
			config := Config{Mode: "custom", URL: "http://127.0.0.1:3128", Username: "alice"}
			s.Require().NoError(m.Save(context.Background(), config, "private-password", false))
			m.Close()
			s.Require().NoError(store.Update(func(values map[string]json.RawMessage) error {
				if change == "missing" {
					delete(values, secretRefKey)
				} else {
					config.URL = "http://127.0.0.1:3129"
					values[preferenceKey], _ = json.Marshal(config)
				}
				return nil
			}))
			restored, err := newManager(store, secrets)
			s.Require().Error(err)
			defer restored.Close()
			state, err := restored.State(context.Background())
			s.Require().NoError(err)
			s.False(state.HasPassword)
			s.Empty(restored.password)
			_, err = proxyRequest(s, restored.Client(), "http://127.0.0.1:1")
			s.Error(err)
			retainedID := restored.secretID
			config.Mode = "direct"
			s.Require().NoError(restored.Save(s.T().Context(), config, "", false))
			s.Equal(config, restored.config)
			s.Equal(retainedID, restored.secretID)
			config.Mode = "custom"
			s.ErrorIs(restored.Save(s.T().Context(), config, "", false), ErrValidation)
			s.Equal("direct", restored.config.Mode)
		})
	}
}

func (s *settingsSuite) TestCredentialCleanupFailureKeepsCommittedPolicy() {
	store := testPreferences(s.T())
	secrets := &memorySecrets{}
	m, err := newManager(store, secrets)
	s.Require().NoError(err)
	defer m.Close()
	s.Require().NoError(m.Save(context.Background(),
		Config{Mode: "custom", URL: "http://127.0.0.1:3128", Username: "alice"}, "private-password", false))
	secrets.mu.Lock()
	secrets.unavailable = true
	secrets.mu.Unlock()
	s.Require().NoError(m.Save(context.Background(), Config{Mode: "direct"}, "", true))
	state, err := m.State(context.Background())
	s.Require().NoError(err)
	s.Equal("direct", state.Config.Mode)
	s.Contains(state.Warning, "old credentials could not be removed")
	values, err := store.Read()
	s.Require().NoError(err)
	s.NotContains(values, secretRefKey)
	var saved Config
	s.Require().NoError(json.Unmarshal(values[preferenceKey], &saved))
	s.Equal(state.Config, saved)
}

func (s *settingsSuite) TestRetainedAuthenticatedProfileDoesNotBlockDirectMode() {
	store := testPreferences(s.T())
	secrets := &memorySecrets{}
	m, err := newManager(store, secrets)
	s.Require().NoError(err)
	c := Config{Mode: "custom", URL: "http://proxy.invalid:3128", Username: "alice"}
	s.Require().NoError(m.Save(s.T().Context(), c, "private-password", false))
	id := m.secretID
	secrets.unavailable = true
	c.Mode = "direct"
	s.NoError(m.Save(s.T().Context(), c, "", false))
	s.Equal(id, m.secretID)
	s.Equal("direct", m.config.Mode)
	m.Close()
	reopened, err := newManager(store, secrets)
	s.Require().NoError(err)
	secrets.mu.Lock()
	secrets.unavailable = false
	secrets.mu.Unlock()
	activeTransport := reopened.dynamic.current.Load()
	state, err := reopened.State(s.T().Context())
	s.Require().NoError(err)
	s.True(state.HasPassword)
	s.Same(activeTransport, reopened.dynamic.current.Load())
	oldID := reopened.secretID
	s.NoError(reopened.Save(s.T().Context(), c, "replacement-password", false))
	s.NotEqual(oldID, reopened.secretID)
	s.Equal("direct", reopened.config.Mode)
	secret, ok, secretErr := secrets.Get(s.T().Context(), reopened.secretID)
	s.Require().NoError(secretErr)
	s.True(ok)
	s.Equal("replacement-password", secret)
	secrets.mu.Lock()
	secrets.unavailable = true
	secrets.mu.Unlock()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, server.URL, nil)
	s.Require().NoError(err)
	resp, err := reopened.Client().Do(request)
	s.Require().NoError(err)
	s.Equal(http.StatusNoContent, resp.StatusCode)
	s.NoError(resp.Body.Close())
}

func (s *settingsSuite) TestEndpointConstructionSupportsIPv6AndRejectsUserinfo() {
	c, field, err := (Endpoint{Protocol: "https", Host: "2001:db8::1", Port: "443"}).Config("custom", "alice")
	s.NoError(err)
	s.Empty(field)
	s.Equal("https://[2001:db8::1]:443", c.URL)
	s.Equal(Endpoint{Protocol: "https", Host: "2001:db8::1", Port: "443"}, ParseEndpoint(c))
	scoped := Endpoint{Protocol: "http", Host: "fe80::1%lo", Port: "8080"}
	scopedConfig, field, err := scoped.Config("custom", "")
	s.Require().NoError(err)
	s.Empty(field)
	s.Equal("http://[fe80::1%25lo]:8080", scopedConfig.URL)
	s.Equal(scoped, ParseEndpoint(scopedConfig))
	_, field, err = (Endpoint{Protocol: "http", Host: "proxy.invalid", Port: "70000"}).Config("custom", "")
	s.ErrorIs(err, ErrValidation)
	s.Equal("port", field)
}

func (s *settingsSuite) TestEndpointKeepsOmittedDefaultPortAndRejectsBadIPv6() {
	store := testPreferences(s.T())
	m, err := newManager(store, &memorySecrets{})
	s.Require().NoError(err)
	defer m.Close()
	c := Config{Mode: "custom", URL: "http://proxy.invalid", Username: "alice"}
	s.Require().NoError(m.Save(s.T().Context(), c, "private-password", false))
	endpoint := ParseEndpoint(c)
	s.Empty(endpoint.Port)
	updated, field, err := endpoint.Config("custom", "alice")
	s.NoError(err)
	s.Empty(field)
	s.Equal(c.URL, updated.URL)
	id := m.secretID
	s.NoError(m.Save(s.T().Context(), updated, "", false))
	s.Equal(id, m.secretID)
	_, field, err = (Endpoint{Protocol: "http", Host: "[invalid:host]"}).Config("custom", "")
	s.ErrorIs(err, ErrValidation)
	s.Equal("host", field)
}

func (s *settingsSuite) TestSavePreservesUnknownNetworkKeys() {
	store := testPreferences(s.T())
	s.NoError(store.Update(func(v map[string]json.RawMessage) error {
		v[preferenceKey] = json.RawMessage(`{"mode":"system","legacy":{"keep":true},"future":"value"}`)
		return nil
	}))
	m, err := newManager(store, &memorySecrets{})
	s.Require().NoError(err)
	defer m.Close()
	s.NoError(m.Save(s.T().Context(), Config{Mode: "direct"}, "", false))
	values, err := store.Read()
	s.Require().NoError(err)
	var saved map[string]json.RawMessage
	s.Require().NoError(json.Unmarshal(values[preferenceKey], &saved))
	s.JSONEq(`{"keep":true}`, string(saved["legacy"]))
	s.JSONEq(`"value"`, string(saved["future"]))
}
