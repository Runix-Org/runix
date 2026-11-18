package networksettings

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"time"

	"github.com/stretchr/testify/require"
	"runix/internal/preferences"
)

func (s *settingsSuite) TestRestartLoadsSecretOnFirstRequest() {
	t := s.T()
	seen := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Proxy-Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	store := preferences.New(t.TempDir())
	secrets := &memorySecrets{}
	original, e := newManager(store, secrets)
	require.NoError(t, e)
	cfg := Config{Mode: "custom", URL: proxy.URL, Username: "alice"}
	require.NoError(t, original.Save(context.Background(), cfg, "persisted-test-password", false))
	original.Close()
	restored, e := newManager(store, secrets)
	require.NoError(t, e)
	defer restored.Close()
	require.Empty(t, restored.password)
	doRequest(s, restored.Client())
	require.Equal(t, "Basic YWxpY2U6cGVyc2lzdGVkLXRlc3QtcGFzc3dvcmQ=", <-seen)
	require.Equal(t, "persisted-test-password", restored.password)
}

func (s *settingsSuite) TestSOCKS5ResolvesLocallyAndBypassesPrivateDestination() {
	t := s.T()
	ips, e := net.DefaultResolver.LookupIPAddr(context.Background(), "localhost")
	require.NoError(t, e)
	require.NotEmpty(t, ips)
	ln, e := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(ips[0].IP.String(), "0"))
	require.NoError(t, e)
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, acceptErr := ln.Accept()
		if acceptErr == nil {
			accepted <- c
		}
	}()
	_, port, e := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, e := dialSOCKS(ctx, "127.0.0.1:1", net.JoinHostPort("localhost", port), "", "", false)
	require.NoError(t, e)
	defer c.Close()
	select {
	case incoming := <-accepted:
		_ = incoming.Close()
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func (s *settingsSuite) TestCustomProxyURLNeverStoresAuthInConfig() {
	t := s.T()
	store := preferences.New(t.TempDir())
	secrets := &memorySecrets{}
	m, e := newManager(store, secrets)
	require.NoError(t, e)
	defer m.Close()
	proxyURL, e := url.Parse("http://127.0.0.1:3128")
	require.NoError(t, e)
	cfg := Config{Mode: "custom", URL: proxyURL.String(), Username: "alice"}
	require.NoError(t, m.Save(context.Background(), cfg, "local-test-secret", false))
	values, e := store.Read()
	require.NoError(t, e)
	require.NotContains(t, string(values[preferenceKey]), "local-test-secret")
	require.NotContains(t, string(values[preferenceKey]), "alice:")
}
