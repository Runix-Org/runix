//go:build generate_assets

// Run from the repository root before compiling the product.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"runix/internal/contentlanguage"
	"runix/internal/translationlanguage"
)

func main() {
	if err := prepare(); err != nil {
		fmt.Fprintln(os.Stderr, "prepare embedded assets:", err)
		os.Exit(1)
	}
}

func prepare() error {
	for path, catalog := range map[string]any{
		"data/languages/content.json":     contentlanguage.Choices(),
		"data/languages/translation.json": translationlanguage.Catalog(),
	} {
		data, err := json.Marshal(catalog)
		if err != nil {
			return err
		}
		if err = save(path, data); err != nil {
			return err
		}
	}

	if err := prepareQML(); err != nil {
		return err
	}

	const root = "data/licenses"

	entries, err := os.ReadDir(root + "/notices")
	if err != nil {
		return err
	}
	names := []string{"inventory.json"}
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, "notices/"+entry.Name())
		}
	}
	files := make(map[string]string, len(names))
	for _, name := range names {
		data, readErr := os.ReadFile(filepath.Join(root, name))
		if readErr != nil {
			return readErr
		}
		if !utf8.Valid(data) {
			return fmt.Errorf("invalid UTF-8 in %s", name)
		}
		files[name] = string(data)
	}
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	return compress(root+"/payload.gz", data)
}

func prepareQML() error {
	paths, err := filepath.Glob("internal/ui/*/*.qml")
	if err != nil {
		return err
	}
	for _, path := range paths {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if err = compress(path+".gz", data); err != nil {
			return err
		}
	}
	return nil
}

func compress(path string, data []byte) error {
	var payload bytes.Buffer
	writer, err := gzip.NewWriterLevel(&payload, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err = writer.Write(data); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	return save(path, payload.Bytes())
}

func save(path string, data []byte) error {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".payload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err != nil {
		return err
	} else if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}
