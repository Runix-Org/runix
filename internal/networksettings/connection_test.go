package networksettings

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
)

func (s *settingsSuite) TestConnectionCheckAcceptsReachableServersAndRejectsClosedPorts() {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	for _, scheme := range []string{"http", "socks5", "socks5h"} {
		s.Run(scheme, func() {
			endpoint := strings.Replace(server.URL, "http:", scheme+":", 1)
			s.NoError(CheckConnection(s.T().Context(), Config{Mode: "custom", URL: endpoint}))
		})
	}
	listener, err := (&net.ListenConfig{}).Listen(s.T().Context(), "tcp", "127.0.0.1:0")
	s.Require().NoError(err)
	endpoint := "http://" + listener.Addr().String()
	s.Require().NoError(listener.Close())
	s.ErrorIs(CheckConnection(s.T().Context(), Config{Mode: "custom", URL: endpoint}), ErrConnection)
	s.ErrorIs(CheckConnection(s.T().Context(), Config{Mode: "custom", URL: "not a URL"}), ErrValidation)
	for _, mode := range []string{"system", "direct"} {
		s.NoError(CheckConnection(s.T().Context(), Config{Mode: mode}))
	}
}

func (s *settingsSuite) TestConnectionCheckVerifiesHTTPSCertificates() {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	err := CheckConnection(s.T().Context(), Config{Mode: "custom", URL: server.URL})
	s.ErrorIs(err, ErrConnection)
	var certificateError x509.UnknownAuthorityError
	s.True(errors.As(err, &certificateError), "an open port alone must not pass HTTPS verification")
}

func (s *settingsSuite) TestConnectionCheckHonorsCancellationDuringTLSHandshake() {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	config := Config{Mode: "custom", URL: strings.Replace(server.URL, "http:", "https:", 1)}
	ctx, cancel := context.WithCancel(s.T().Context())
	cancel()
	s.ErrorIs(CheckConnection(ctx, config), context.Canceled)

	// A TCP listener accepts the connection but never sends a TLS handshake.
	listener, err := (&net.ListenConfig{}).Listen(s.T().Context(), "tcp", "127.0.0.1:0")
	s.Require().NoError(err)
	defer listener.Close()
	config.URL = "https://" + listener.Addr().String()
	ctx, cancel = context.WithTimeout(s.T().Context(), 50*time.Millisecond)
	defer cancel()
	err = CheckConnection(ctx, config)
	s.ErrorIs(err, ErrConnection)
	s.ErrorIs(err, context.DeadlineExceeded)
}
