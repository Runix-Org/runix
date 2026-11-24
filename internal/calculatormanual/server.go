package calculatormanual

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	assets "runix/data/calculatormanual"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	idleTimeout       = 30 * time.Second
	maxHeaderBytes    = 8 << 10
)

// Server lazily serves the embedded calculator manual on loopback.
// Its zero value is ready for use.
type Server struct {
	mu     sync.Mutex
	closed bool
	url    string
	http   *http.Server
	done   chan struct{}
}

// URL starts the server on first use and returns the manual index URL.
func (s *Server) URL() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errors.New("calculator manual server is closed")
	}
	if s.url != "" {
		return s.url, nil
	}

	var token [24]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("create calculator manual URL: %w", err)
	}
	prefix := "/" + hex.EncodeToString(token[:])
	// This loopback-only bind does not resolve or contact a remote host; Close owns its lifetime.
	listener, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx
	if err != nil {
		return "", fmt.Errorf("listen for calculator manual: %w", err)
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return "", errors.New("calculator manual listener has an unexpected address")
	}
	port := strconv.Itoa(address.Port)
	handler, err := manualHandler(prefix, "127.0.0.1:"+port)
	if err != nil {
		return "", errors.Join(err, listener.Close())
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	s.http = server
	s.url = "http://127.0.0.1:" + port + prefix + "/index.html"
	s.done = make(chan struct{})
	done := s.done
	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()
	return s.url, nil
}

// Close permanently stops the server. It is safe to call concurrently with URL.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	server := s.http
	done := s.done
	s.mu.Unlock()
	if server == nil {
		return nil
	}
	err := server.Close()
	<-done
	return err
}

func manualHandler(prefix, expectedHost string) (http.Handler, error) {
	index, err := assets.Assets.ReadFile("index.html")
	if err != nil {
		return nil, fmt.Errorf("read calculator manual index: %w", err)
	}
	style, err := assets.Assets.ReadFile("style.css")
	if err != nil {
		return nil, fmt.Errorf("read calculator manual stylesheet: %w", err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != expectedHost {
			http.Error(w, "invalid host", http.StatusMisdirectedRequest)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix+"/")
		if name != "index.html" && name != "style.css" || path.Clean(name) != name || strings.Contains(name, "/") {
			http.NotFound(w, r)
			return
		}
		content := index
		contentType := "text/html; charset=utf-8"
		if name == "style.css" {
			content = style
			contentType = "text/css; charset=utf-8"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; style-src 'self'; img-src 'self' data:; font-src 'self'; "+
				"base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(content)
		}
	}), nil
}
