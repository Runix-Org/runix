package networksettings

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// ErrConnection identifies an unreachable proxy or an invalid HTTPS proxy TLS connection.
var ErrConnection = errors.New("could not connect to the proxy. Check its address, port and TLS settings")

// CheckConnection opens and closes a connection to a custom proxy without sending credentials or a request.
// HTTPS also verifies the server certificate. Other modes have no explicit server to check.
func CheckConnection(ctx context.Context, config Config) error {
	if err := validate(config); err != nil {
		return fmt.Errorf("%w: %w", ErrValidation, err)
	}
	if config.Mode != "custom" {
		return nil
	}
	endpoint, _ := url.Parse(config.URL)
	scheme := strings.ToLower(endpoint.Scheme)
	port := endpoint.Port()
	if port == "" {
		switch scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	address := net.JoinHostPort(endpoint.Hostname(), port)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var connection net.Conn
	var err error
	if scheme == "https" {
		dialer := tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12}}
		connection, err = dialer.DialContext(ctx, "tcp", address)
	} else {
		connection, err = (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConnection, err)
	}
	_ = connection.Close()
	return nil
}
