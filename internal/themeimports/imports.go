package themeimports

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"runix/internal/theme"
)

const MaxSize = 1 << 20

func directory(root string) string { return filepath.Join(root, "runix", "themes", "imports") }

// Load reads valid regular import files without modifying invalid or unsafe files.
func Load(root string) (map[string][]byte, error) {
	result := map[string][]byte{}
	dir := directory(root)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return result, fmt.Errorf("refusing unsafe theme import directory %s", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return result, err
	}
	var failures []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		info, statErr := os.Lstat(path)
		if statErr != nil || !info.Mode().IsRegular() {
			failures = append(failures, fmt.Sprintf("%s: not a regular file", name))
			continue
		}
		if info.Size() > MaxSize {
			failures = append(failures, fmt.Sprintf("%s: file is too large", name))
			continue
		}
		data, readErr := readRegular(path)
		if readErr != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", name, readErr))
			continue
		}
		if name != fmt.Sprintf("%x.json", sha256.Sum256(data)) {
			failures = append(failures, fmt.Sprintf("%s: filename does not match content identity", name))
			continue
		}
		parsed, parseErr := theme.Parse(data)
		if parseErr != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", name, parseErr))
			continue
		}
		id := "imports/" + name
		result[id] = []byte(parsed.Original)
	}
	if len(failures) > 0 {
		return result, fmt.Errorf("load theme imports: %s", strings.Join(failures, "; "))
	}
	return result, nil
}

// readRegular rejects symlinks and devices before reading a bounded original document.
func readRegular(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("theme source must be a regular file")
	}
	if info.Size() > MaxSize {
		return nil, errors.New("theme file is too large")
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxSize+1))
	if err == nil && len(data) > MaxSize {
		return nil, errors.New("theme file is too large")
	}
	return data, err
}
