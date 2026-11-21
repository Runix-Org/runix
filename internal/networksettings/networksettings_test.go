package networksettings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/preferences"
)

type settingsSuite struct{ suite.Suite }

func TestNetworkSettingsSuite(t *testing.T) { suite.Run(t, new(settingsSuite)) }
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
	manager, err := newManager(preferences.New(s.T().TempDir()), &memorySecrets{})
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
	manager, err := newManager(preferences.New(s.T().TempDir()), secrets)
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
	store := preferences.New(s.T().TempDir())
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
	store := preferences.New(s.T().TempDir())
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
	root := s.T().TempDir()
	store := preferences.New(root)
	secrets := &memorySecrets{}
	m, e := newManager(store, secrets)
	s.Require().NoError(e)
	defer m.Close()
	// Corrupt the config destination after manager construction; Store refuses its replacement.
	path := root + "/runix/config.json"
	s.Require().NoError(os.MkdirAll(path, 0o700))
	err := m.Save(context.Background(),
		Config{Mode: "custom", URL: "http://proxy.invalid:3128", Username: "alice"}, "never-persist-this", false)
	s.Error(err)
	s.Empty(secrets.values)
	s.Equal("system", m.config.Mode)
}

func (s *settingsSuite) TestInvalidPersistedConfigReturnsFailClosedManager() {
	store := preferences.New(s.T().TempDir())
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
	m, e := newManager(preferences.New(s.T().TempDir()), &memorySecrets{})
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

func (s *settingsSuite) TestLockedStorageRejectsCachedCredentials() {
	seen := make(chan string, 2)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Proxy-Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	secrets := &memorySecrets{}
	m, err := newManager(preferences.New(s.T().TempDir()), secrets)
	s.Require().NoError(err)
	defer m.Close()
	s.Require().NoError(m.Save(context.Background(),
		Config{Mode: "custom", URL: proxy.URL, Username: "alice"}, "private-password", false))
	doRequest(s, m.Client())
	s.NotEmpty(<-seen)
	secrets.mu.Lock()
	secrets.locked = true
	secrets.mu.Unlock()
	_, err = proxyRequest(s, m.Client(), "http://target.invalid")
	s.Require().Error(err)
	s.Empty(seen, "locked storage must not send cached credentials")
	secrets.mu.Lock()
	secrets.locked = false
	secrets.mu.Unlock()
	doRequest(s, m.Client())
	s.NotEmpty(<-seen)
}

func (s *settingsSuite) TestMissingOrMismatchedReferenceCannotReuseCredentials() {
	for _, change := range []string{"missing", "different-proxy"} {
		s.Run(change, func() {
			store := preferences.New(s.T().TempDir())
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
		})
	}
}

func (s *settingsSuite) TestCredentialCleanupFailureKeepsCommittedPolicy() {
	store := preferences.New(s.T().TempDir())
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
