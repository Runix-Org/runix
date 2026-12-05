package appearance

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"runix/internal/themeimports"
)

func migrateLegacyImports(configHome, themesRoot string) (map[string]string, error) {
	legacy, err := themeimports.Load(configHome)
	if len(legacy) == 0 && err == nil {
		return nil, nil
	}
	var failures []error
	if err != nil {
		failures = append(failures, err)
	}
	if err := ensureRealDirectory(themesRoot); err != nil {
		return nil, errorsJoin(failures, err)
	}
	mappings := make(map[string]string, len(legacy))
	for oldID, original := range legacy {
		relative := strings.TrimPrefix(oldID, "imports/")
		if relative == oldID || relative == "" || filepath.IsAbs(relative) || strings.Contains(relative, "..") {
			failures = append(failures, fmt.Errorf("invalid legacy theme identity %q", oldID))
			continue
		}
		destination := filepath.Join(themesRoot, "imports", filepath.FromSlash(relative))
		if writeErr := publishOriginal(destination, original); writeErr != nil {
			failures = append(failures, fmt.Errorf("migrate %s: %w", oldID, writeErr))
			continue
		}
		mappings[oldID] = "user/imports/" + filepath.ToSlash(relative)
	}
	return mappings, errorsJoin(failures)
}

func ensureRealDirectory(path string) error {
	info, err := os.Lstat(path)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing unsafe theme directory %s", path)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	if mkdirErr := os.Mkdir(path, 0o700); mkdirErr != nil && !os.IsExist(mkdirErr) {
		return mkdirErr
	}
	info, err = os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing unsafe theme directory %s", path)
	}
	return nil
}

func publishOriginal(path string, data []byte) error {
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	if err := ensureRealDirectory(directory); err != nil {
		return err
	}
	if existing, err := readMigrationFile(path); err == nil {
		if bytes.Equal(existing, data) {
			return nil
		}
		return fmt.Errorf("destination already contains different data")
	} else if !os.IsNotExist(err) {
		return err
	}
	temporary, err := os.CreateTemp(directory, ".theme-migrate-*")
	if err != nil {
		return err
	}
	tempPath := temporary.Name()
	defer os.Remove(tempPath)
	if chmodErr := temporary.Chmod(0o600); chmodErr != nil {
		_ = temporary.Close()
		return chmodErr
	}
	if _, writeErr := temporary.Write(data); writeErr != nil {
		_ = temporary.Close()
		return writeErr
	}
	if syncErr := temporary.Sync(); syncErr != nil {
		_ = temporary.Close()
		return syncErr
	}
	if closeErr := temporary.Close(); closeErr != nil {
		return closeErr
	}
	if linkErr := os.Link(tempPath, path); linkErr != nil {
		if os.IsExist(linkErr) {
			return publishOriginal(path, data)
		}
		return linkErr
	}
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func errorsJoin(failures []error, extra ...error) error {
	all := append(failures, extra...)
	filtered := all[:0]
	for _, err := range all {
		if err != nil {
			filtered = append(filtered, err)
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return fmt.Errorf("%w", errors.Join(filtered...))
}

func readMigrationFile(path string) ([]byte, error) {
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
	if !info.Mode().IsRegular() || info.Size() > themeimports.MaxSize {
		return nil, fmt.Errorf("destination is not a bounded regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, themeimports.MaxSize+1))
	if err == nil && len(data) > themeimports.MaxSize {
		return nil, fmt.Errorf("destination is too large")
	}
	return data, err
}
