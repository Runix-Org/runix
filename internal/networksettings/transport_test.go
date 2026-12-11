package networksettings

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/stretchr/testify/require"
)

func (s *settingsSuite) TestCaptureProxyRoutesHTTPSWithoutDirectFallback() {
	seen := make(chan *http.Request, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r
		h, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "Hijacking is unavailable", http.StatusInternalServerError)
			return
		}
		conn, buffered, err := h.Hijack()
		if err != nil {
			return
		}
		_, _ = io.WriteString(buffered, "HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = buffered.Flush()
		_ = conn.Close()
	}))
	defer proxy.Close()

	manager, err := newManager(testPreferences(s.T()), &memorySecrets{})
	s.Require().NoError(err)
	defer manager.Close()
	s.Require().NoError(manager.Save(s.T().Context(), Config{Mode: "custom", URL: proxy.URL}, "", false))
	transport, revision, err := manager.CaptureProxy(s.T().Context(), []string{"target.invalid"})
	s.Require().NoError(err)
	s.Equal(manager.PolicyRevision(), revision)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	request, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet,
		"https://target.invalid/", nil)
	s.Require().NoError(err)
	response, err := client.Do(request)
	if response != nil {
		s.NoError(response.Body.Close())
	}
	s.Error(err)
	select {
	case request := <-seen:
		s.Equal(http.MethodConnect, request.Method)
		s.Equal("target.invalid:443", request.Host)
	case <-s.T().Context().Done():
		s.FailNow("captured request did not reach the configured proxy")
	}
}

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
	m, e := newManager(testPreferences(t), secrets)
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
	manager, err := newManager(testPreferences(t), &memorySecrets{})
	require.NoError(t, err)
	defer manager.Close()
	require.NoError(t, manager.Save(context.Background(),
		Config{Mode: "custom", URL: "socks5h://" + ln.Addr().String(), Username: "alice"}, "test-secret", false))
	transport, _, err := manager.CaptureProxy(context.Background(), []string{"remote.example"})
	require.NoError(t, err)
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet,
		"https://remote.example/", nil)
	require.NoError(t, err)
	response, err := (&http.Client{Transport: transport}).Do(request)
	if response != nil {
		require.NoError(t, response.Body.Close())
	}
	require.Error(t, err)
	select {
	case host := <-observed:
		require.Equal(t, "remote.example", host)
	case err := <-failure:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("captured SOCKS5H request did not reach the proxy")
	}
}

func (s *settingsSuite) TestHTTPSProxyUsesVerifiedTLS() {
	seen := make(chan bool, 1)
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.TLS != nil && r.URL.Hostname() == "target.invalid"
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	m, err := newManager(testPreferences(s.T()), &memorySecrets{})
	s.Require().NoError(err)
	defer m.Close()
	s.Require().NoError(m.Save(context.Background(), Config{Mode: "custom", URL: proxy.URL}, "", false))
	transport, _, err := m.CaptureProxy(s.T().Context(), []string{"target.invalid"})
	s.Require().NoError(err)
	defer transport.CloseIdleConnections()
	roots := x509.NewCertPool()
	roots.AddCert(proxy.Certificate())
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	_, err = proxyRequest(s, &http.Client{Transport: transport}, "https://target.invalid/path")
	s.Error(err)
	s.True(<-seen)
}

func (s *settingsSuite) TestStrictSOCKS5LocalDNSNeverBypassesProxy() {
	for _, local := range []bool{false, true} {
		s.Run(map[bool]string{false: "public address uses SOCKS", true: "local address is rejected"}[local], func() {
			dns, err := (&net.ListenConfig{}).ListenPacket(s.T().Context(), "udp", "127.0.0.1:0")
			s.Require().NoError(err)
			defer dns.Close()
			go func() {
				buffer := make([]byte, 512)
				for {
					n, peer, readErr := dns.ReadFrom(buffer)
					if readErr != nil {
						return
					}
					if n < 16 {
						continue
					}
					questionEnd := 12
					for questionEnd < n && buffer[questionEnd] != 0 {
						questionEnd += int(buffer[questionEnd]) + 1
					}
					questionEnd += 5
					if questionEnd > n {
						continue
					}
					response := append([]byte(nil), buffer[:questionEnd]...)
					binary.BigEndian.PutUint16(response[2:4], 0x8180)
					binary.BigEndian.PutUint16(response[10:12], 0)
					if binary.BigEndian.Uint16(response[questionEnd-4:questionEnd-2]) == 1 {
						binary.BigEndian.PutUint16(response[6:8], 1)
						address := []byte{203, 0, 113, 10}
						if local {
							address = []byte{127, 0, 0, 1}
						}
						response = append(response, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4)
						response = append(response, address...)
					}
					_, _ = dns.WriteTo(response, peer)
				}
			}()
			previous := net.DefaultResolver
			net.DefaultResolver = &net.Resolver{
				PreferGo: true,
				Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "udp", dns.LocalAddr().String())
				},
			}
			defer func() { net.DefaultResolver = previous }()
			proxy, err := (&net.ListenConfig{}).Listen(s.T().Context(), "tcp", "127.0.0.1:0")
			s.Require().NoError(err)
			defer proxy.Close()
			observed := make(chan []byte, 1)
			go func() {
				connection, acceptErr := proxy.Accept()
				if acceptErr != nil {
					return
				}
				defer connection.Close()
				_ = connection.SetDeadline(time.Now().Add(time.Second))
				greeting := make([]byte, 3)
				if _, readErr := io.ReadFull(connection, greeting); readErr != nil {
					return
				}
				if _, writeErr := connection.Write([]byte{5, 0}); writeErr != nil {
					return
				}
				request := make([]byte, 10)
				if _, readErr := io.ReadFull(connection, request); readErr != nil {
					return
				}
				observed <- request
				_, _ = connection.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
			}()
			manager, err := newManager(testPreferences(s.T()), &memorySecrets{})
			s.Require().NoError(err)
			defer manager.Close()
			s.Require().NoError(manager.Save(s.T().Context(),
				Config{Mode: "custom", URL: "socks5://" + proxy.Addr().String()}, "", false))
			transport, _, err := manager.CaptureProxy(s.T().Context(), []string{"destination.example"})
			s.Require().NoError(err)
			defer transport.CloseIdleConnections()
			ctx, cancel := context.WithTimeout(s.T().Context(), time.Second)
			defer cancel()
			target := "destination.example:443"
			if local {
				_, port, splitErr := net.SplitHostPort(proxy.Addr().String())
				s.Require().NoError(splitErr)
				target = net.JoinHostPort("destination.example", port)
			}
			connection, err := transport.DialContext(ctx, "tcp", target)
			if connection != nil {
				_ = connection.Close()
			}
			if local {
				s.Require().Error(err)
				return
			}
			s.Require().NoError(err)
			select {
			case request := <-observed:
				s.Equal([]byte{5, 1, 0, 1, 203, 0, 113, 10, 1, 187}, request)
			case <-ctx.Done():
				s.FailNow("locally resolved destination did not reach SOCKS proxy")
			}
		})
	}
}
