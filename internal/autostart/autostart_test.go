package autostart

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type autostartSuite struct{ suite.Suite }

func TestAutostartSuite(t *testing.T) { suite.Run(t, new(autostartSuite)) }

func (s *autostartSuite) TestRejectParentSymlink() {
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	target := filepath.Join(root, "elsewhere")
	s.Require().NoError(os.Mkdir(target, 0o700))
	s.Require().NoError(os.Symlink(target, filepath.Join(root, "autostart")))
	m, err := New("/usr/bin/runix")
	s.Require().NoError(err)
	snapshot, err := m.Set(true)
	s.Error(err)
	s.NotEmpty(snapshot.Error)
	s.Equal(filepath.Join(root, "autostart", "runix.desktop"), snapshot.Path)
	_, err = os.Stat(filepath.Join(target, "runix.desktop"))
	s.ErrorIs(err, os.ErrNotExist)
}

func (s *autostartSuite) TestRefusePublicEntryWithoutRemovingIt() {
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	m, err := New("/usr/bin/runix")
	s.Require().NoError(err)
	snapshot, err := m.Set(true)
	s.Require().NoError(err)
	s.Require().NoError(os.Chmod(snapshot.Path, 0o644))
	actual, err := m.Read()
	s.Error(err)
	s.NotEmpty(actual.Error)
	_, err = m.Set(false)
	s.Error(err)
	info, err := os.Stat(snapshot.Path)
	s.Require().NoError(err)
	s.Equal(os.FileMode(0o644), info.Mode().Perm())
}

func (s *autostartSuite) TestManagedEntryEscapingAndIdempotentChanges() {
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	m, err := New("/opt/Runix %launcher\\bin/quote\"$`")
	s.Require().NoError(err)
	before, err := m.Read()
	s.Require().NoError(err)
	s.False(before.Enabled)
	first, err := m.Set(true)
	s.Require().NoError(err)
	s.True(first.Enabled)
	contents, err := os.ReadFile(first.Path)
	s.Require().NoError(err)
	want := `"/opt/Runix %%launcher` + `\\\\` + `bin/quote` + `\\"` + `\\$` + `\\` + "`" + `" --start-hidden`
	s.Contains(string(contents), "Exec="+want+"\n")
	again, err := m.Set(true)
	s.Require().NoError(err)
	s.True(again.Enabled)
	removed, err := m.Set(false)
	s.Require().NoError(err)
	s.False(removed.Enabled)
	_, err = os.Stat(first.Path)
	s.ErrorIs(err, os.ErrNotExist)
}

func (s *autostartSuite) TestPreserveModifiedAndSymlinkEntries() {
	root := s.T().TempDir()
	s.T().Setenv("XDG_CONFIG_HOME", root)
	m, err := New("/usr/bin/runix")
	s.Require().NoError(err)
	s.Require().NoError(os.MkdirAll(filepath.Dir(m.path), 0o700))
	user := []byte("[Desktop Entry]\nName=User\n")
	s.Require().NoError(os.WriteFile(m.path, user, 0o600))
	snapshot, err := m.Set(true)
	s.Error(err)
	s.NotEmpty(snapshot.Error)
	actual, err := os.ReadFile(m.path)
	s.Require().NoError(err)
	s.Equal(user, actual)
	s.Require().NoError(os.Remove(m.path))
	target := filepath.Join(root, "user.desktop")
	s.Require().NoError(os.WriteFile(target, user, 0o600))
	s.Require().NoError(os.Symlink(target, m.path))
	_, err = m.Set(false)
	s.Error(err)
	destination, err := os.Readlink(m.path)
	s.Require().NoError(err)
	s.Equal(target, destination)
}

func (s *autostartSuite) TestRejectInvalidExecutablePaths() {
	for _, path := range []string{"runix", "/usr/bin/runix\n--evil"} {
		s.Run(path, func() {
			_, err := New(path)
			s.Error(err)
		})
	}
}

func (s *autostartSuite) TestDisablePreservesEntryChangedAfterEnable() {
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	m, err := New("/usr/bin/runix")
	s.Require().NoError(err)
	snapshot, err := m.Set(true)
	s.Require().NoError(err)
	s.Require().True(snapshot.Enabled)
	user := []byte("user modification")
	s.Require().NoError(os.WriteFile(snapshot.Path, user, 0o600))
	disabled, err := m.Set(false)
	s.Error(err)
	s.NotEmpty(disabled.Error)
	contents, err := os.ReadFile(snapshot.Path)
	s.Require().NoError(err)
	s.Equal(user, contents)
}
