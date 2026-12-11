package translation

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
)

type catalogCacheSuite struct{ suite.Suite }

func TestCatalogCacheSuite(t *testing.T) { suite.Run(t, new(catalogCacheSuite)) }

func (s *catalogCacheSuite) TestSaveLoadPrivatePathAndAtomicReplacement() {
	cache := catalogCache{root: filepath.Join(s.T().TempDir(), "cache")}
	require := s.Require()
	require.NoError(cache.save("provider-variant", []byte(`{"v":1}`)))
	path := filepath.Join(cache.root, "runix", "translation")
	for _, dir := range []string{path, filepath.Join(cache.root, "runix")} {
		info, err := os.Stat(dir)
		require.NoError(err)
		s.Equal(os.FileMode(0o700), info.Mode().Perm())
	}
	info, err := os.Stat(filepath.Join(path, "provider-variant.json"))
	require.NoError(err)
	s.Equal(os.FileMode(0o600), info.Mode().Perm())
	require.NoError(cache.save("provider-variant", []byte(`{"v":2}`)))
	got, err := cache.load("provider-variant")
	require.NoError(err)
	s.Equal([]byte(`{"v":2}`), got)
}

func (s *catalogCacheSuite) TestDefaultRootUsesXDGAndAbsoluteHomeFallback() {
	t := s.T()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "xdg"))
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	s.Equal(filepath.Clean(os.Getenv("XDG_CACHE_HOME")), defaultCatalogCache().root)
	t.Setenv("XDG_CACHE_HOME", "relative")
	s.Equal(filepath.Join(os.Getenv("HOME"), ".cache"), defaultCatalogCache().root)
	t.Setenv("HOME", "relative")
	s.Empty(defaultCatalogCache().root)
}

func (s *catalogCacheSuite) TestRejectsUnsafeKeysAndSymlinks() {
	cache := catalogCache{root: filepath.Join(s.T().TempDir(), "cache")}
	s.Error(cache.save("../secret", []byte("x")))
	require := s.Require()
	require.NoError(os.MkdirAll(filepath.Join(cache.root, "runix"), 0o700))
	require.NoError(os.Symlink(s.T().TempDir(), filepath.Join(cache.root, "runix", "translation")))
	s.Error(cache.save("provider", []byte("x")))
}

func (s *catalogCacheSuite) TestRejectsOversizedCacheFile() {
	cache := catalogCache{root: filepath.Join(s.T().TempDir(), "cache")}
	require := s.Require()
	require.NoError(cache.save("provider", []byte("ok")))
	path := filepath.Join(cache.root, "runix", "translation", "provider.json")
	require.NoError(os.WriteFile(path, make([]byte, catalogCacheMaxBytes+1), 0o600))
	_, err := cache.load("provider")
	s.Error(err)
	s.Error(cache.save("provider", make([]byte, catalogCacheMaxBytes+1)))
	s.Require().NoError(cache.save("provider", []byte("rebuilt")))
	data, err := cache.load("provider")
	s.Require().NoError(err)
	s.Equal([]byte("rebuilt"), data)
}

func (s *catalogCacheSuite) TestFailedSavePreservesPreviousBytes() {
	cache := catalogCache{root: filepath.Join(s.T().TempDir(), "cache")}
	require := s.Require()
	require.NoError(cache.save("provider", []byte("previous")))
	path := filepath.Join(cache.root, "runix", "translation", "provider.json")
	require.NoError(os.Chmod(path, 0o644))
	s.Error(cache.save("provider", []byte("replacement")))
	require.NoError(os.Chmod(path, 0o600))
	got, err := cache.load("provider")
	require.NoError(err)
	s.Equal([]byte("previous"), got)
}
