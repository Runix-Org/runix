package networksettings

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/stretchr/testify/require"
	"runix/internal/preferences"
)

func (s *settingsSuite) TestHTTPProxyCONNECTAndErrorRedaction() {
	t := s.T()
	seen := make(chan *http.Request, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r
		h, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "Hijacking is unavailable", http.StatusInternalServerError)
			return
		}
		c, b, e := h.Hijack()
		if e != nil {
			return
		}
		_, _ = io.WriteString(b, "HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = b.Flush()
		_ = c.Close()
	}))
	defer proxy.Close()
	secrets := &memorySecrets{}
	m, e := newManager(preferences.New(t.TempDir()), secrets)
	require.NoError(t, e)
	defer m.Close()
	require.NoError(t, m.Save(context.Background(),
		Config{Mode: "custom", URL: proxy.URL, Username: "test-user"}, "test-password", false))
	_, e = proxyRequest(s, m.Client(), "https://target.invalid/")
	require.Error(t, e)
	require.Contains(t, e.Error(), "proxy request failed")
	r := <-seen
	require.Equal(t, http.MethodConnect, r.Method)
	require.Equal(t, "target.invalid:443", r.Host)
	require.Equal(t, "Basic "+base64.StdEncoding.EncodeToString([]byte("test-user:test-password")),
		r.Header.Get("Proxy-Authorization"))
	require.NotContains(t, e.Error(), "test-password")
}

func (s *settingsSuite) TestSOCKS5HUsesRemoteDomainAndAuthHandshake() {
	t := s.T()
	ln, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, listenErr)
	defer ln.Close()
	observed := make(chan string, 1)
	failure := make(chan error, 1)
	go func() {
		c, e := ln.Accept()
		if e != nil {
			failure <- e
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		g := make([]byte, 2)
		if _, e = io.ReadFull(r, g); e != nil {
			failure <- e
			return
		}
		methods := make([]byte, int(g[1]))
		if _, e = io.ReadFull(r, methods); e != nil {
			failure <- e
			return
		}
		if _, e = c.Write([]byte{5, 2}); e != nil {
			failure <- e
			return
		}
		auth := make([]byte, 2)
		if _, e = io.ReadFull(r, auth); e != nil {
			failure <- e
			return
		}
		u := make([]byte, int(auth[1]))
		if _, e = io.ReadFull(r, u); e != nil {
			failure <- e
			return
		}
		plen := []byte{0}
		if _, e = io.ReadFull(r, plen); e != nil {
			failure <- e
			return
		}
		p := make([]byte, int(plen[0]))
		if _, e = io.ReadFull(r, p); e != nil {
			failure <- e
			return
		}
		if _, e = c.Write([]byte{1, 0}); e != nil {
			failure <- e
			return
		}
		head := make([]byte, 4)
		if _, e = io.ReadFull(r, head); e != nil {
			failure <- e
			return
		}
		length := []byte{0}
		if _, e = io.ReadFull(r, length); e != nil {
			failure <- e
			return
		}
		domain := make([]byte, int(length[0]))
		if _, e = io.ReadFull(r, domain); e != nil {
			failure <- e
			return
		}
		port := make([]byte, 2)
		if _, e = io.ReadFull(r, port); e != nil {
			failure <- e
			return
		}
		observed <- string(domain)
		_, _ = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, e := dialSOCKS(ctx, ln.Addr().String(), "remote.example:443", "alice", "test-secret", true)
	require.NoError(t, e)
	defer c.Close()
	select {
	case host := <-observed:
		require.Equal(t, "remote.example", host)
	case e := <-failure:
		t.Fatal(e)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func (s *settingsSuite) TestHTTPSProxyUsesVerifiedTLS() {
	seen := make(chan bool, 1)
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.TLS != nil && r.URL.Hostname() == "target.invalid"
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	m, err := newManager(preferences.New(s.T().TempDir()), &memorySecrets{})
	s.Require().NoError(err)
	defer m.Close()
	s.Require().NoError(m.Save(context.Background(), Config{Mode: "custom", URL: proxy.URL}, "", false))
	roots := x509.NewCertPool()
	roots.AddCert(proxy.Certificate())
	transport, ok := m.dynamic.current.Load().rt.(*http.Transport)
	s.Require().True(ok)
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	doRequest(s, m.Client())
	s.True(<-seen)
}
