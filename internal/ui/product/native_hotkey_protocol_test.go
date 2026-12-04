package product

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func (s *nativeHotkeySuite) TestProtocolRebindAndOwnershipLifetime() {
	flags, err := exec.CommandContext(s.T().Context(), "pkg-config", "--cflags", "--libs",
		"Qt6Gui", "wayland-client", "wayland-server", "xkbcommon").Output()
	s.Require().NoError(err)
	cflags := strings.Fields(string(flags))
	directory := s.T().TempDir()
	object := filepath.Join(directory, "protocol.o")
	args := append([]string{"-fPIC", "-c", "xx-hotkey-v1-protocol.c", "-o", object}, cflags...)
	output, err := exec.CommandContext(s.T().Context(), "cc", args...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	s.Require().NoError(os.Chmod(object, 0o600))
	activationObject := filepath.Join(directory, "activation-protocol.o")
	args = append([]string{"-fPIC", "-c", "native_dialog_protocol.c", "-o", activationObject}, cflags...)
	output, err = exec.CommandContext(s.T().Context(), "cc", args...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	binary := filepath.Join(directory, "native-hotkey-protocol")
	args = append([]string{
		"-std=c++17", "-fPIC", "-no-pie",
		"testdata/native_hotkey_protocol.cpp", object, activationObject,
	}, cflags...)
	args = append(args, "-o", binary)
	output, err = exec.CommandContext(s.T().Context(), "g++", args...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	s.Require().NoError(os.Chmod(binary, 0o700))
	output, err = exec.CommandContext(s.T().Context(), binary).CombinedOutput()
	s.Require().NoError(err, "%s", output)
}
