package shared_test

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

// runQtTestSubprocess gives each QApplication a fresh process. Qt initialization
// can hang when another test recreates QApplication on a different OS thread.
func runQtTestSubprocess(t *testing.T) bool {
	t.Helper()
	const childEnv = "RUNIX_SHARED_QT_TEST"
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
