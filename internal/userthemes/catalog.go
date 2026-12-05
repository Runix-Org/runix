package userthemes

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"runix/internal/theme"
)

const MaxSize = 1 << 20

// Problem describes one path that could not be considered during a scan.
type Problem struct {
	Path string
	Err  error
}

// Snapshot is an immutable catalog and the diagnostics from the same scan.
type Snapshot struct {
	Catalog  *theme.Catalog
	Problems []Problem
}

// Load recursively catalogs bounded regular JSON theme files under root.
// A missing root is an empty catalog; inaccessible roots and files are reported.
func Load(root string) Snapshot {
	sources := make(map[string][]byte)
	problems := make([]Problem, 0)
	rootInfo, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return emptySnapshot()
	}
	if err != nil {
		return Snapshot{Catalog: emptyCatalog(), Problems: []Problem{{Path: ".", Err: err}}}
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return Snapshot{
			Catalog:  emptyCatalog(),
			Problems: []Problem{{Path: ".", Err: errors.New("theme root is not a real directory")}},
		}
	}
	var visit func(string, string)
	visit = func(dir, rel string) {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			problems = append(problems, Problem{Path: displayPath(rel), Err: readErr})
			return
		}
		for _, entry := range entries {
			childRel := entry.Name()
			if rel != "" {
				childRel = filepath.Join(rel, entry.Name())
			}
			full := filepath.Join(dir, entry.Name())
			info, statErr := os.Lstat(full)
			if statErr != nil {
				problems = append(problems, Problem{Path: filepath.ToSlash(childRel), Err: statErr})
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 {
				if strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
					problems = append(problems, Problem{
						Path: filepath.ToSlash(childRel), Err: errors.New("symbolic links are not theme files"),
					})
				}
				continue
			}
			if info.IsDir() {
				visit(full, childRel)
				continue
			}
			if filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			if !info.Mode().IsRegular() {
				problems = append(problems, Problem{
					Path: filepath.ToSlash(childRel), Err: errors.New("theme is not a regular file"),
				})
				continue
			}
			data, readErr := readTheme(full, info)
			if readErr != nil {
				problems = append(problems, Problem{Path: filepath.ToSlash(childRel), Err: readErr})
				continue
			}
			id := "user/" + filepath.ToSlash(childRel)
			if _, parseErr := theme.Parse(data); parseErr != nil {
				problems = append(problems, Problem{Path: filepath.ToSlash(childRel), Err: parseErr})
				continue
			}
			sources[id] = data
		}
	}
	visit(root, "")
	catalog, err := theme.NewCatalog(sources)
	if err != nil {
		problems = append(problems, Problem{Path: ".", Err: err})
		catalog = emptyCatalog()
	}
	sort.Slice(problems, func(i, j int) bool { return problems[i].Path < problems[j].Path })
	return Snapshot{Catalog: catalog, Problems: problems}
}

func readTheme(path string, initial os.FileInfo) ([]byte, error) {
	if initial.Size() > MaxSize {
		return nil, fmt.Errorf("theme exceeds %d bytes", MaxSize)
	}
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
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
		return nil, errors.New("theme is not a regular file")
	}
	limited, err := io.ReadAll(io.LimitReader(file, MaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(limited) > MaxSize {
		return nil, fmt.Errorf("theme exceeds %d bytes", MaxSize)
	}
	return limited, nil
}

func displayPath(rel string) string {
	if rel == "" {
		return "."
	}
	return filepath.ToSlash(rel)
}

func emptyCatalog() *theme.Catalog {
	catalog, _ := theme.NewCatalog(map[string][]byte{})
	return catalog
}

func emptySnapshot() Snapshot { return Snapshot{Catalog: emptyCatalog()} }
