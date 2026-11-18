package calculator

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

const (
	cacheDirectoryMode = 0o700
	cachePayloadMode   = 0o600
)

var cacheTempSequence atomic.Uint64

// extractPayload publishes the embedded bridge under a path derived from its
// content. All managed path components are opened without following symlinks.
func extractPayload(payload []byte) (string, error) {
	if len(payload) == 0 {
		return "", errors.New("embedded calculator payload is empty")
	}
	root, err := cacheRoot()
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(payload)
	digest := hex.EncodeToString(hash[:])
	path := filepath.Join(root, "runix", "native", digest, "calculator.so")
	fd, err := openAbsoluteDirectory(root)
	if err != nil {
		return path, fmt.Errorf("open calculator cache root %q: %w", root, err)
	}
	defer func() { unix.Close(fd) }()
	for _, component := range []string{"runix", "native"} {
		next, openErr := ensurePrivateDir(fd, component)
		if openErr != nil {
			return path, fmt.Errorf("prepare calculator cache directory %q: %w", filepath.Dir(path), openErr)
		}
		unix.Close(fd)
		fd = next
	}
	next, err := ensurePrivateDir(fd, digest)
	if err != nil {
		return path, fmt.Errorf("prepare calculator cache directory %q: %w", filepath.Dir(path), err)
	}
	unix.Close(fd)
	fd = next
	if err := verifyPayloadAt(fd, payload, digest); err == nil {
		return path, nil
	} else if !errors.Is(err, unix.ENOENT) {
		return path, fmt.Errorf(
			"verify calculator cache payload %q: %w; remove the unsafe entry and check again", path, err,
		)
	}
	if err := publishPayloadAt(fd, payload, digest); err != nil {
		return path, fmt.Errorf("publish calculator cache payload %q: %w; check cache write access", path, err)
	}
	return path, nil
}

func cacheRoot() (string, error) {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache != "" && filepath.IsAbs(cache) {
		return filepath.Clean(cache), nil
	}
	home := os.Getenv("HOME")
	if home == "" || !filepath.IsAbs(home) {
		return "", errors.New("calculator cache requires an absolute XDG_CACHE_HOME or HOME")
	}
	return filepath.Join(filepath.Clean(home), ".cache"), nil
}

func openAbsoluteDirectory(path string) (int, error) {
	if !filepath.IsAbs(path) {
		return -1, fmt.Errorf("path is not absolute: %q", path)
	}
	// Ancestors require lookup only, not directory enumeration permission.
	fd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, component := range strings.Split(strings.TrimPrefix(filepath.Clean(path), "/"), "/") {
		if component == "" {
			continue
		}
		if ancestorErr := checkCacheAncestor(fd); ancestorErr != nil {
			unix.Close(fd)
			return -1, ancestorErr
		}
		next, openErr := unix.Openat(fd, component, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(openErr, unix.ENOENT) {
			makeErr := unix.Mkdirat(fd, component, cacheDirectoryMode)
			if makeErr != nil && !errors.Is(makeErr, unix.EEXIST) {
				unix.Close(fd)
				return -1, makeErr
			}
			next, openErr = unix.Openat(fd, component, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		unix.Close(fd)
		if openErr != nil {
			return -1, openErr
		}
		fd = next
	}
	if ancestorErr := checkCacheAncestor(fd); ancestorErr != nil {
		unix.Close(fd)
		return -1, ancestorErr
	}
	return fd, nil
}

// A foreign user must not be able to replace an ancestor between verification
// and dlopen. Sticky shared roots such as /tmp protect user-owned children.
func checkCacheAncestor(fd int) error {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if stat.Uid != 0 && int(stat.Uid) != os.Geteuid() {
		return errors.New("cache ancestor is owned by another user; choose a user-owned cache directory")
	}
	if stat.Mode&0o022 != 0 && stat.Mode&unix.S_ISVTX == 0 {
		return errors.New("cache ancestor allows other users to replace entries; use a private cache directory")
	}
	return nil
}

func ensurePrivateDir(parent int, name string) (int, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		makeErr := unix.Mkdirat(parent, name, cacheDirectoryMode)
		if makeErr != nil && !errors.Is(makeErr, unix.EEXIST) {
			return -1, makeErr
		}
		fd, err = unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	}
	if err != nil {
		return -1, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if int(stat.Uid) != os.Geteuid() || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		unix.Close(fd)
		return -1, fmt.Errorf("directory %q is not owned by this user", name)
	}
	if stat.Mode&0o7777 != cacheDirectoryMode {
		if err := unix.Fchmod(fd, cacheDirectoryMode); err != nil {
			unix.Close(fd)
			return -1, fmt.Errorf("set calculator cache directory %q permissions to 0700: %w", name, err)
		}
	}
	return fd, nil
}

func verifyPayloadAt(dirfd int, payload []byte, digest string) error {
	fd, err := unix.Openat(dirfd, "calculator.so", unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "calculator.so")
	defer f.Close()
	var stat unix.Stat_t
	if statErr := unix.Fstat(fd, &stat); statErr != nil {
		return statErr
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || int(stat.Uid) != os.Geteuid() || stat.Mode&0o7777 != cachePayloadMode {
		return errors.New("cached calculator payload is not a user-owned regular 0600 file")
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(payload))+1))
	if err != nil {
		return err
	}
	actual := sha256.Sum256(data)
	if len(data) != len(payload) || hex.EncodeToString(actual[:]) != digest {
		return errors.New("cached calculator payload failed SHA-256 integrity verification")
	}
	return nil
}

func publishPayloadAt(dirfd int, payload []byte, digest string) error {
	name := fmt.Sprintf(".calculator-%s-%d-%d", digest, os.Getpid(), cacheTempSequence.Add(1))
	flags := unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(dirfd, name, flags, cachePayloadMode)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() {
		f.Close()
		// Best effort for a private temporary file; successful rename already removed this name.
		_ = unix.Unlinkat(dirfd, name, 0)
	}()
	if _, err := f.Write(payload); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := unix.Renameat2(dirfd, name, dirfd, "calculator.so", unix.RENAME_NOREPLACE); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return verifyPayloadAt(dirfd, payload, digest)
		}
		return err
	}
	return verifyPayloadAt(dirfd, payload, digest)
}
