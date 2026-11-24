package calculator

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type runtimeSuite struct{ suite.Suite }

func TestRuntimeSuite(t *testing.T) { suite.Run(t, new(runtimeSuite)) }

func (s *runtimeSuite) SetupTest() {
	// Native formatting and diagnostics otherwise inherit the user's locale.
	s.T().Setenv("LC_ALL", "C")
	s.T().Setenv("XDG_CACHE_HOME", s.T().TempDir())
	s.T().Setenv("XDG_DATA_HOME", s.T().TempDir())
	s.T().Setenv("XDG_CONFIG_HOME", s.T().TempDir())
	Shared().Close()
	s.T().Cleanup(Shared().Close)
}

func (s *runtimeSuite) command(program string, args ...string) *exec.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	s.T().Cleanup(cancel)
	return exec.CommandContext(ctx, program, args...)
}

func (s *runtimeSuite) TestFormattingOptionsBecomeImmutableAtFirstProbe() {
	runtime := Runtime{}
	options := PrintOptions{
		DecimalPoint: ",", ArgumentSeparator: ";", ZeroDigit: "0", TimeLocale: "de-DE",
	}
	s.Require().NoError(runtime.SetFormatting(options))
	s.Require().NoError(runtime.SetFormatting(options))
	runtime.Probe()
	s.Require().NoError(runtime.SetFormatting(options))
	options.DecimalPoint = "."
	s.Error(runtime.SetFormatting(options))
}

func (s *runtimeSuite) TestRepeatedLifetimeAndCacheRecovery() {
	r := Shared()
	for range 3 {
		started := time.Now()
		state := r.Probe()
		s.Require().Equal(Available, state.Status, state.Detail)
		s.NotEmpty(state.BuildVersion)
		s.T().Logf("native initialization: %s, libqalculate headers %s", time.Since(started), state.BuildVersion)
		s.Require().NoError(os.Remove(state.Path))
		recovered := r.Probe()
		s.Equal(Available, recovered.Status, recovered.Detail)
		s.Equal(state.BuildVersion, recovered.BuildVersion)
		_, err := os.Stat(recovered.Path)
		s.NoError(err)
		r.Close()
		s.Equal(NotLoaded, r.State().Status)
		r.Close()
	}
}

func (s *runtimeSuite) TestFailedProbeClearsAfterRepair() {
	r := Shared()
	state := r.Probe()
	s.Require().Equal(Available, state.Status, state.Detail)
	r.Close()
	s.Require().NoError(os.WriteFile(state.Path, []byte("corrupted"), 0o600))
	s.Equal(CacheFailure, r.Probe().Status)
	s.Require().NoError(os.Remove(state.Path))
	repaired := r.Probe()
	s.Equal(Available, repaired.Status, repaired.Detail)
	s.Empty(repaired.Detail)
}

func (s *runtimeSuite) compileShared(source string) string {
	s.T().Helper()
	dir := s.T().TempDir()
	input := filepath.Join(dir, "fixture.c")
	output := filepath.Join(dir, "fixture.so")
	s.Require().NoError(os.WriteFile(input, []byte(source), 0o600))
	command := s.command("cc", "-shared", "-fPIC", "-o", output, input)
	data, err := command.CombinedOutput()
	s.Require().NoError(err, "%s", data)
	s.Require().NoError(os.Chmod(output, 0o600))
	return output
}

func (s *runtimeSuite) TestABIAndInitializationFailures() {
	const symbols = `
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
uint32_t runix_calculator_abi(void) { return ABI; }
const char *runix_calculator_version(void) { return "fixture"; }
int runix_calculator_open(const void *options, char **error) { ` +
		`(void)options; *error = strdup("fixture failure"); return STATUS; }
void runix_calculator_close(void) {}
void runix_calculator_release(char *error) { free(error); }
`
	cases := []struct {
		name   string
		source string
		status Status
	}{
		{"abi", "#define ABI 1\n#define STATUS 0\n" + symbols, IncompatibleABI},
		{"symbols", "int unrelated(void) { return 0; }", IncompatibleABI},
		{"initialization", "#define ABI 5\n#define STATUS 1\n" + symbols, Initialization},
		{"version", "#define ABI 5\n#define STATUS 2\n" + symbols, VersionMismatch},
		{"definitions", "#define ABI 5\n#define STATUS 3\n" + symbols, Definitions},
	}
	for _, item := range cases {
		s.Run(item.name, func() {
			module, status, detail := loadModule(s.compileShared(item.source), PrintOptions{})
			s.Nil(module)
			s.Equal(item.status, status, detail)
			s.NotEmpty(detail)
		})
	}
}

// glibc's audit namespace rejects the real bridge's libqalculate dependency.
// No system files are moved and no production availability flag is involved.
func (s *runtimeSuite) TestMissingDependency() {
	if os.Getenv("RUNIX_CALCULATOR_AUDIT_CHILD") == "1" {
		state := Shared().Probe()
		s.Equal(MissingDependency, state.Status, state.Detail)
		s.Contains(state.Detail, "libqalculate")
		s.Contains(state.Detail, "Other runix features remain available")
		return
	}
	audit := s.compileShared(`
#define _GNU_SOURCE
#include <link.h>
#include <stdint.h>
#include <string.h>
unsigned int la_version(unsigned int version) { return LAV_CURRENT; }
char *la_objsearch(const char *name, uintptr_t *cookie, unsigned int flag) {
    if (strstr(name, "libqalculate.so")) return "/runix-missing-dependency/libqalculate.so";
    return (char *)name;
}
`)
	executable, err := os.Executable()
	s.Require().NoError(err)
	command := s.command(executable, "-test.run=^TestRuntimeSuite$/^TestMissingDependency$", "-test.v")
	command.Env = append(os.Environ(), "LD_AUDIT="+audit, "RUNIX_CALCULATOR_AUDIT_CHILD=1")
	output, err := command.CombinedOutput()
	s.Require().NoError(err, "%s", output)
	s.Contains(string(output), "--- PASS: TestRuntimeSuite/TestMissingDependency")
	s.T().Log(strings.TrimSpace(string(output)))
}

func (s *runtimeSuite) TestAvailabilityGuidanceClassification() {
	cases := []struct {
		state      Availability
		statusText string
		guidance   []string
	}{
		{Availability{Status: MissingDependency}, "libqalculate is missing", []string{
			"Arch Linux: libqalculate", "Debian 13: libqalculate23 and libqalculate-data",
			"Ubuntu 26.04: libqalculate23 and libqalculate-data",
			"No separate runix bridge package",
		}},
		{
			Availability{Status: CacheFailure, Path: "/managed/cache/bridge.so"},
			"cache problem",
			[]string{"writable", "/managed/cache/bridge.so"},
		},
		{
			Availability{Status: LoadFailure, Path: "/managed/cache/bridge.so"},
			"could not be loaded",
			[]string{"noexec", "/managed/cache/bridge.so"},
		},
		{Availability{Status: IncompatibleABI}, "bridge is incompatible", []string{"ABI"}},
		{Availability{Status: VersionMismatch}, "version is incompatible", []string{"compatible"}},
		{Availability{Status: Definitions}, "definitions are missing", []string{"data package"}},
		{Availability{Status: Initialization}, "initialization failed", []string{"could not initialize"}},
	}
	for _, item := range cases {
		s.Run(item.statusText, func() {
			status, guidance := DescribeAvailability(item.state)
			s.Contains(status, item.statusText)
			for _, phrase := range item.guidance {
				s.Contains(guidance, phrase)
			}
		})
	}
	_, guidance := DescribeAvailability(Availability{Status: Available, BuildVersion: "5.5"})
	s.Contains(guidance, "remain available after its system package is removed")
}
