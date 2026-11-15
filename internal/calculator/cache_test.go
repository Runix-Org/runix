package calculator

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"
	"golang.org/x/sys/unix"
)

type cacheSuite struct {
	suite.Suite
	temp string
}

func TestCacheSuite(t *testing.T) {
	suite.Run(t, new(cacheSuite))
}

func (s *cacheSuite) SetupTest() {
	s.temp = s.T().TempDir()
	s.T().Setenv("XDG_CACHE_HOME", filepath.Join(s.temp, "cache"))
	s.T().Setenv("HOME", s.temp)
}

func (s *cacheSuite) TestExtractsAndRecoversMissingPayload() {
	payload := []byte("native calculator bridge")
	path, err := extractPayload(payload)
	s.Require().NoError(err)
	s.Equal(filepath.Join(s.temp, "cache", "runix", "native", digestPayload(payload), "calculator.so"), path)
	info, err := os.Stat(path)
	s.Require().NoError(err)
	s.Equal(os.FileMode(0o600), info.Mode().Perm())
	contents, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(payload, contents)
	s.Require().NoError(os.Remove(path))
	path, err = extractPayload(payload)
	s.Require().NoError(err)
	contents, err = os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(payload, contents)
}

func (s *cacheSuite) TestRejectsCorruptPayload() {
	payload := []byte("bridge")
	path, err := extractPayload(payload)
	s.Require().NoError(err)
	s.Require().NoError(os.WriteFile(path, []byte("corrupt"), 0o600))
	_, err = extractPayload(payload)
	s.ErrorContains(err, "integrity")
}

func (s *cacheSuite) TestRejectsUnsafeManagedDirectoryAndPayload() {
	payload := []byte("bridge")
	root := filepath.Join(s.temp, "cache")
	s.Require().NoError(os.MkdirAll(root, 0o700))
	s.Require().NoError(os.Symlink(s.temp, filepath.Join(root, "runix")))
	_, err := extractPayload(payload)
	s.Error(err)

	s.Require().NoError(os.Remove(filepath.Join(root, "runix")))
	s.Require().NoError(os.Mkdir(filepath.Join(root, "runix"), 0o755))
	_, err = extractPayload(payload)
	s.ErrorContains(err, "mode 0700")
}

func (s *cacheSuite) TestRejectsSymlinkPayload() {
	payload := []byte("bridge")
	path, err := extractPayload(payload)
	s.Require().NoError(err)
	target := filepath.Join(s.temp, "outside")
	s.Require().NoError(os.WriteFile(target, payload, 0o600))
	s.Require().NoError(os.Remove(path))
	s.Require().NoError(os.Symlink(target, path))
	_, err = extractPayload(payload)
	s.Error(err)
}

func (s *cacheSuite) TestConcurrentExtraction() {
	payload := []byte("concurrent bridge")
	const workers = 16
	paths := make([]string, workers)
	errs := make([]error, workers)
	var group sync.WaitGroup
	for i := range paths {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			paths[index], errs[index] = extractPayload(payload)
		}(i)
	}
	group.Wait()
	for i := range paths {
		s.Require().NoError(errs[i])
		s.Equal(paths[0], paths[i])
	}
	contents, err := os.ReadFile(paths[0])
	s.Require().NoError(err)
	s.Equal(payload, contents)
}

func (s *cacheSuite) TestXDGAndHomeFallback() {
	payload := []byte("fallback")
	s.T().Setenv("XDG_CACHE_HOME", "relative")
	path, err := extractPayload(payload)
	s.Require().NoError(err)
	s.True(strings.HasPrefix(path, filepath.Join(s.temp, ".cache")))
	_, err = os.Stat(path)
	s.NoError(err)
}

func (s *cacheSuite) TestRequiresAbsoluteFallbackAndReportsExtractionFailure() {
	s.T().Setenv("XDG_CACHE_HOME", "")
	s.T().Setenv("HOME", "relative")
	_, err := extractPayload([]byte("payload"))
	s.ErrorContains(err, "absolute")

	s.T().Setenv("HOME", s.temp)
	cache := filepath.Join(s.temp, "blocked")
	s.Require().NoError(os.WriteFile(cache, []byte("not directory"), 0o600))
	s.T().Setenv("XDG_CACHE_HOME", cache)
	_, err = extractPayload([]byte("payload"))
	s.Error(err)
}

func (s *cacheSuite) TestRejectsUnsafePayloadTypesAndModes() {
	payload := []byte("bridge")
	path, err := extractPayload(payload)
	s.Require().NoError(err)
	s.Require().NoError(os.Chmod(path, 0o644))
	_, err = extractPayload(payload)
	s.ErrorContains(err, "0600")
	s.Require().NoError(os.Remove(path))
	s.Require().NoError(unix.Mkfifo(path, 0o600))
	_, err = extractPayload(payload)
	s.ErrorContains(err, "regular")
}

func (s *cacheSuite) TestReadOnlyCacheCannotPublish() {
	root := filepath.Join(s.temp, "cache")
	s.Require().NoError(os.Mkdir(root, 0o500))
	s.T().Cleanup(func() { s.NoError(os.Chmod(root, 0o700)) })
	path, err := extractPayload([]byte("bridge"))
	s.ErrorContains(err, "permission denied")
	s.Contains(path, filepath.Join(root, "runix", "native"))
}

func (s *cacheSuite) TestRejectsReplaceableCacheRoot() {
	root := filepath.Join(s.temp, "cache")
	s.Require().NoError(os.Mkdir(root, 0o700))
	s.Require().NoError(os.Chmod(root, 0o777))
	_, err := extractPayload([]byte("bridge"))
	s.ErrorContains(err, "replace entries")
}

func digestPayload(payload []byte) string {
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:])
}
