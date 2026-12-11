package translation

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

const (
	catalogCacheDirectoryMode = 0o700
	catalogCacheFileMode      = 0o600
	catalogCacheMaxBytes      = 1 << 20
)

var (
	catalogCacheKeyPattern = regexp.MustCompile(`^[a-z0-9-]+$`)
	catalogCacheTempSeq    atomic.Uint64
)

type catalogCache struct{ root string }

func defaultCatalogCache() catalogCache {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache != "" && filepath.IsAbs(cache) {
		return catalogCache{root: filepath.Clean(cache)}
	}
	home := os.Getenv("HOME")
	if home == "" || !filepath.IsAbs(home) {
		return catalogCache{}
	}
	return catalogCache{root: filepath.Join(filepath.Clean(home), ".cache")}
}

func (c catalogCache) load(key string) ([]byte, error) {
	if !validCatalogCacheKey(key) {
		return nil, errors.New("invalid translation catalog cache key")
	}
	fd, err := c.openCacheDir(false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	return readCatalogCacheFile(fd, key+".json")
}

func (c catalogCache) save(key string, data []byte) error {
	if !validCatalogCacheKey(key) {
		return errors.New("invalid translation catalog cache key")
	}
	if len(data) > catalogCacheMaxBytes {
		return errors.New("translation catalog cache data exceeds size limit")
	}
	fd, err := c.openCacheDir(true)
	if err != nil {
		return errors.New("cannot prepare translation catalog cache")
	}
	defer unix.Close(fd)
	name := key + ".json"
	temp := fmt.Sprintf(".catalog-%d-%d", os.Getpid(), catalogCacheTempSeq.Add(1))
	tempFD, err := unix.Openat(
		fd, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, catalogCacheFileMode,
	)
	if err != nil {
		return errors.New("cannot create translation catalog cache file")
	}
	f := os.NewFile(uintptr(tempFD), temp)
	defer func() {
		_ = f.Close()
		_ = unix.Unlinkat(fd, temp, 0)
	}()
	if _, err := f.Write(data); err != nil {
		return errors.New("cannot write translation catalog cache file")
	}
	if err := f.Sync(); err != nil {
		return errors.New("cannot sync translation catalog cache file")
	}
	if err := f.Close(); err != nil {
		return errors.New("cannot close translation catalog cache file")
	}
	if err := validateCatalogCacheTarget(fd, name); err != nil && !errors.Is(err, unix.ENOENT) {
		return errors.New("unsafe translation catalog cache target")
	}
	if err := unix.Renameat(fd, temp, fd, name); err != nil {
		return errors.New("cannot publish translation catalog cache file")
	}
	return nil
}

func validCatalogCacheKey(key string) bool { return catalogCacheKeyPattern.MatchString(key) }

func (c catalogCache) openCacheDir(create bool) (int, error) {
	if c.root == "" || !filepath.IsAbs(c.root) {
		return -1, errors.New("translation catalog cache root is unavailable")
	}
	fd, err := openCatalogDirectory(c.root, create)
	if err != nil {
		return -1, errors.New("cannot access translation catalog cache")
	}
	runix, err := ensureCatalogPrivateDir(fd, "runix", create)
	unix.Close(fd)
	if err != nil {
		return -1, errors.New("cannot access translation catalog cache")
	}
	translation, err := ensureCatalogPrivateDir(runix, "translation", create)
	unix.Close(runix)
	if err != nil {
		return -1, errors.New("cannot access translation catalog cache")
	}
	return translation, nil
}

func openCatalogDirectory(path string, create bool) (int, error) {
	fd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Clean(path), "/"), "/") {
		if part == "" {
			continue
		}
		if err := checkCatalogAncestor(fd); err != nil {
			unix.Close(fd)
			return -1, err
		}
		next, openErr := unix.Openat(fd, part, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(openErr, unix.ENOENT) && create {
			mkdirErr := unix.Mkdirat(fd, part, catalogCacheDirectoryMode)
			if mkdirErr != nil && !errors.Is(mkdirErr, unix.EEXIST) {
				unix.Close(fd)
				return -1, mkdirErr
			}
			next, openErr = unix.Openat(fd, part, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		unix.Close(fd)
		if openErr != nil {
			return -1, openErr
		}
		fd = next
	}
	if err := checkCatalogAncestor(fd); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func checkCatalogAncestor(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Uid != 0 && int(st.Uid) != os.Geteuid() {
		return errors.New("unsafe cache ancestor owner")
	}
	if st.Mode&0o022 != 0 && st.Mode&unix.S_ISVTX == 0 {
		return errors.New("unsafe cache ancestor permissions")
	}
	return nil
}

func ensureCatalogPrivateDir(parent int, name string, create bool) (int, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) && create {
		mkdirErr := unix.Mkdirat(parent, name, catalogCacheDirectoryMode)
		if mkdirErr != nil && !errors.Is(mkdirErr, unix.EEXIST) {
			return -1, mkdirErr
		}
		fd, err = unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if int(st.Uid) != os.Geteuid() || st.Mode&unix.S_IFMT != unix.S_IFDIR ||
		st.Mode&0o7777 != catalogCacheDirectoryMode {
		unix.Close(fd)
		return -1, errors.New("unsafe private cache directory")
	}
	return fd, nil
}

func validateCatalogCacheTarget(dirfd int, name string) error {
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || int(st.Uid) != os.Geteuid() || st.Mode&0o7777 != catalogCacheFileMode {
		return errors.New("unsafe cache file")
	}
	return nil
}

func readCatalogCacheFile(dirfd int, name string) ([]byte, error) {
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("translation catalog cache is unavailable")
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st unix.Stat_t
	if statErr := unix.Fstat(fd, &st); statErr != nil || st.Mode&unix.S_IFMT != unix.S_IFREG ||
		int(st.Uid) != os.Geteuid() || st.Mode&0o7777 != catalogCacheFileMode || st.Size > catalogCacheMaxBytes {
		return nil, errors.New("translation catalog cache is unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(f, catalogCacheMaxBytes+1))
	if err != nil || len(data) > catalogCacheMaxBytes {
		return nil, errors.New("translation catalog cache is unavailable")
	}
	return data, nil
}
