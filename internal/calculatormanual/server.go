package calculatormanual

import (
	"sync"

	"runix/data/manual"
	"runix/internal/offlinemanual"
)

// Server lazily serves the embedded calculator manual on loopback.
// Its zero value is ready for use.
type Server struct {
	once   sync.Once
	server offlinemanual.Server
}

// URL starts the server on first use and returns the manual index URL.
func (s *Server) URL() (string, error) {
	s.once.Do(func() { s.server.Assets = manual.Calculator })
	return s.server.URL()
}

// Close permanently stops the server. It is safe to call concurrently with URL.
func (s *Server) Close() error {
	s.once.Do(func() { s.server.Assets = manual.Calculator })
	return s.server.Close()
}
