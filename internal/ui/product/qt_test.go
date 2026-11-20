package product

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// runQtTestSubprocess keeps each QApplication lifetime in a fresh process.
// Recreating it on another Go test's OS thread can hang inside Qt initialization.
// It returns true in the parent after running the same test in the child.
func runQtTestSubprocess(t *testing.T) bool {
	t.Helper()
	const childEnv = "RUNIX_PRODUCT_QT_TEST"
	if os.Getenv(childEnv) == t.Name() {
		return false
	}
	executable, err := os.Executable()
	require.NoError(t, err)
	pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(t.Name()), "/", "$/^") + "$"
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, "-test.run="+pattern, "-test.timeout=10s", "-test.v")
	command.Env = append(os.Environ(), childEnv+"="+t.Name())
	output, err := command.CombinedOutput()
	require.NoError(t, err, "%s", output)
	t.Log(strings.TrimSpace(string(output)))
	return true
}
