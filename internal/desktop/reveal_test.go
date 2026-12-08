package desktop

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/suite"
)

type FileRevealSuite struct{ suite.Suite }

func TestFileRevealSuite(t *testing.T) { suite.Run(t, new(FileRevealSuite)) }

func (s *FileRevealSuite) revealer(address string) *FileRevealer {
	return NewFileRevealer([]string{"DBUS_SESSION_BUS_ADDRESS=" + address})
}

func (s *FileRevealSuite) privateBus() string {
	program, err := exec.LookPath("dbus-daemon")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			s.T().Skip("verification requires dbus-daemon")
		}
		s.Require().NoError(err)
	}
	directory, err := os.MkdirTemp("/tmp", "rxbus")
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = os.RemoveAll(directory) })
	address := "unix:path=" + filepath.Join(directory, "bus")
	config := `<busconfig><type>session</type><listen>` + address + `</listen><auth>EXTERNAL</auth>` +
		`<policy context="default"><allow send_destination="*"/><allow receive_sender="*"/>` +
		`<allow own="*"/></policy></busconfig>`
	configPath := filepath.Join(directory, "bus.conf")
	s.Require().NoError(os.WriteFile(configPath, []byte(config), 0o600))
	command := exec.CommandContext(s.T().Context(), program,
		"--nofork", "--config-file="+configPath, "--print-address=1")
	stdout, err := command.StdoutPipe()
	s.Require().NoError(err)
	command.Stderr = os.Stderr
	s.Require().NoError(command.Start())
	s.T().Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	line := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		if scanner.Scan() {
			line <- scanner.Text()
		} else {
			line <- ""
		}
	}()
	select {
	case address := <-line:
		s.Require().NotEmpty(address)
		return address
	case <-time.After(5 * time.Second):
		s.FailNow("private D-Bus did not start")
	}
	return ""
}

func (s *FileRevealSuite) connect(address string) *dbus.Conn {
	connection, err := dbus.Connect(address)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = connection.Close() })
	return connection
}

func (s *FileRevealSuite) TestShowItemsPreservesLogicalURIAndWireArguments() {
	address := s.privateBus()
	connection := s.connect(address)
	var callCount atomic.Int32
	calls := make(chan dbus.Message, 2)
	s.Require().NoError(connection.ExportMethodTable(map[string]interface{}{
		"ShowItems": func(message dbus.Message, uris []string, startupID string) *dbus.Error {
			callCount.Add(1)
			message.Body = []interface{}{uris, startupID}
			calls <- message
			return nil
		},
	}, "/org/freedesktop/FileManager1", "org.freedesktop.FileManager1"))
	_, err := connection.RequestName("org.freedesktop.FileManager1", dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)

	directory := s.T().TempDir()
	logical := filepath.Join(directory, "space % # ü ? separator.desktop")
	target := filepath.Join(directory, "target.desktop")
	s.Require().NoError(os.WriteFile(target, []byte("fixture"), 0o600))
	s.Require().NoError(os.Symlink(target, logical))
	s.Require().NoError(s.revealer(address).Reveal(context.Background(), logical))
	message := <-calls
	s.Equal("org.freedesktop.FileManager1", message.Headers[dbus.FieldDestination].Value())
	s.Equal(dbus.ObjectPath("/org/freedesktop/FileManager1"), message.Headers[dbus.FieldPath].Value())
	s.Equal("ShowItems", message.Headers[dbus.FieldMember].Value())
	s.Equal("org.freedesktop.FileManager1", message.Headers[dbus.FieldInterface].Value())
	s.Equal([]interface{}{[]string{"file://" + directory +
		"/space%20%25%20%23%20%C3%BC%20%3F%20separator.desktop"}, ""}, message.Body)
	s.Equal(int32(1), callCount.Load())
}

func (s *FileRevealSuite) TestInvalidFilesFailBeforeConnecting() {
	revealer := s.revealer("")
	directory := s.T().TempDir()
	for _, path := range []string{
		"relative.desktop", filepath.Join(directory, "missing.desktop"),
		filepath.Join(directory, "folder.desktop"),
	} {
		if strings.HasSuffix(path, "folder.desktop") {
			s.Require().NoError(os.Mkdir(path, 0o700))
		}
		s.Run(path, func() { s.Error(revealer.Reveal(context.Background(), path)) })
	}
}

func (s *FileRevealSuite) TestMissingBusAndServiceDoNotRetry() {
	path := filepath.Join(s.T().TempDir(), "valid.desktop")
	s.Require().NoError(os.WriteFile(path, []byte("fixture"), 0o600))
	s.Error(s.revealer("").Reveal(context.Background(), path))
	s.Error(s.revealer("unix:path=/missing/runix-bus").Reveal(context.Background(), path))
	address := s.privateBus()
	connection := s.connect(address)
	_, err := connection.RequestName("org.runix.Other", dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)
	s.Error(s.revealer(address).Reveal(context.Background(), path))
}

func (s *FileRevealSuite) TestCancellationInterruptsSingleCallWithoutRetry() {
	address := s.privateBus()
	connection := s.connect(address)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var calls atomic.Int32
	s.Require().NoError(connection.ExportMethodTable(map[string]interface{}{
		"ShowItems": func([]string, string) *dbus.Error {
			calls.Add(1)
			started <- struct{}{}
			<-release
			return nil
		},
	}, "/org/freedesktop/FileManager1", "org.freedesktop.FileManager1"))
	_, err := connection.RequestName("org.freedesktop.FileManager1", dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "valid.desktop")
	s.Require().NoError(os.WriteFile(path, []byte("fixture"), 0o600))
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- s.revealer(address).Reveal(ctx, path) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		s.FailNow("ShowItems did not reach private bus")
	}
	cancel()
	s.Error(<-result)
	close(release)
	s.Equal(int32(1), calls.Load())
}

func (s *FileRevealSuite) TestDeadlineAndUnavailableMethod() {
	address := s.privateBus()
	connection := s.connect(address)
	_, err := connection.RequestName("org.freedesktop.FileManager1", dbus.NameFlagDoNotQueue)
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "valid.desktop")
	s.Require().NoError(os.WriteFile(path, []byte("fixture"), 0o600))
	s.Error(s.revealer(address).Reveal(s.T().Context(), path), "missing method must fail without fallback")
	release := make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	s.Require().NoError(connection.ExportMethodTable(map[string]interface{}{
		"ShowItems": func([]string, string) *dbus.Error {
			calls.Add(1)
			<-release
			return nil
		},
	}, "/org/freedesktop/FileManager1", "org.freedesktop.FileManager1"))
	ctx, cancel := context.WithTimeout(s.T().Context(), 100*time.Millisecond)
	defer cancel()
	s.ErrorIs(s.revealer(address).Reveal(ctx, path), context.DeadlineExceeded)
	s.Equal(int32(1), calls.Load(), "a timed-out handoff must not be retried")
}
