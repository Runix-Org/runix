// Package thememanual delivers offline help for user theme files.
package thememanual

import (
	"sync"

	"runix/data/manual"
	"runix/internal/offlinemanual"
)

// Server lazily serves the embedded theme help page. Its zero value is ready for use.
type Server struct {
	once   sync.Once
	server offlinemanual.Server
}

// URL starts the loopback server on first use and returns the help page URL.
func (s *Server) URL() (string, error) {
	s.once.Do(func() { s.server.Assets = manual.Themes })
	return s.server.URL()
}

// Close stops the help server and joins its worker.
func (s *Server) Close() error {
	s.once.Do(func() { s.server.Assets = manual.Themes })
	return s.server.Close()
}
