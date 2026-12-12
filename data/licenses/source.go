// Package licenses exposes the curated, local third-party notice inventory.
package licenses

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"runtime"
	"strings"
	"sync"

	"runix/data/icons"
	"runix/data/themes"
)

// Component describes one shipped or linked third-party component.
type Component struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Purpose      string   `json:"purpose"`
	Version      string   `json:"version"`
	Distribution string   `json:"distribution"`
	License      string   `json:"license"`
	URLs         []string `json:"urls"`
	Text         string   `json:"text"`
}

//go:embed payload.gz
var payload []byte

type record struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Purpose      string   `json:"purpose"`
	Version      string   `json:"version"`
	Distribution string   `json:"distribution"`
	License      string   `json:"license"`
	URLs         []string `json:"urls"`
	Notices      []string `json:"notices"`
	Sources      []string `json:"sources"`
}

var cache struct {
	sync.Once
	components []Component
	err        error
}

// Load returns the complete curated inventory. Returned slices are independent copies.
func Load() ([]Component, error) {
	cache.Do(load)
	if cache.err != nil {
		return nil, cache.err
	}
	out := make([]Component, len(cache.components))
	for i, component := range cache.components {
		out[i] = component
		out[i].URLs = append([]string(nil), component.URLs...)
	}
	return out, nil
}

// Contains reports whether id belongs to a valid inventory.
func Contains(id string) bool {
	if strings.TrimSpace(id) == "" {
		return false
	}
	cache.Do(load)
	if cache.err != nil {
		return false
	}
	for i := range cache.components {
		if cache.components[i].ID == id {
			return true
		}
	}
	return false
}

type notices map[string]string

func (n notices) ReadFile(name string) ([]byte, error) {
	text, ok := n[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(text), nil
}

func load() {
	reader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		cache.err = fmt.Errorf("open license payload: %w", err)
		return
	}
	defer reader.Close()
	var files notices
	if err = json.NewDecoder(reader).Decode(&files); err != nil {
		cache.err = fmt.Errorf("decode license payload: %w", err)
		return
	}
	var entries []record
	if err = json.Unmarshal([]byte(files["inventory.json"]), &entries); err != nil {
		cache.err = fmt.Errorf("decode license inventory: %w", err)
		return
	}
	cache.components, cache.err = build(entries, files, sourceText)
}

func build(
	entries []record,
	noticeFS interface{ ReadFile(string) ([]byte, error) },
	resolveSource func(string) (string, error),
) ([]Component, error) {
	seen := make(map[string]bool, len(entries))
	components := make([]Component, 0, len(entries))
	for _, entry := range entries {
		if entry.ID == "" || strings.ContainsAny(entry.ID, "/\\") || seen[entry.ID] ||
			strings.TrimSpace(entry.Name) == "" || strings.TrimSpace(entry.Purpose) == "" ||
			strings.TrimSpace(entry.License) == "" || len(entry.Notices)+len(entry.Sources) == 0 {
			return nil, fmt.Errorf("invalid license inventory entry %q", entry.ID)
		}
		seen[entry.ID] = true
		for _, address := range entry.URLs {
			parsed, err := url.Parse(address)
			if err != nil || parsed.Host == "" || parsed.User != nil ||
				(parsed.Scheme != "https" && parsed.Scheme != "http") {
				return nil, fmt.Errorf("component %s has an invalid source link", entry.ID)
			}
		}
		if entry.ID == "go-runtime" {
			entry.Version = runtime.Version()
		}
		var text strings.Builder
		for _, source := range entry.Sources {
			value, err := resolveSource(source)
			if err != nil {
				return nil, fmt.Errorf("component %s source %s: %w", entry.ID, source, err)
			}
			text.WriteString(value)
			if !strings.HasSuffix(value, "\n") {
				text.WriteByte('\n')
			}
		}
		for _, notice := range entry.Notices {
			value, err := noticeFS.ReadFile("notices/" + notice)
			if err != nil {
				return nil, fmt.Errorf("component %s notice %s: %w", entry.ID, notice, err)
			}
			if len(value) == 0 {
				return nil, fmt.Errorf("component %s notice %s is empty", entry.ID, notice)
			}
			text.Write(value)
			if value[len(value)-1] != '\n' {
				text.WriteByte('\n')
			}
		}
		if text.Len() == 0 {
			return nil, fmt.Errorf("component %s has no notice text", entry.ID)
		}
		components = append(components, Component{
			entry.ID, entry.Name, entry.Purpose, entry.Version, entry.Distribution, entry.License,
			append([]string(nil), entry.URLs...), text.String(),
		})
	}
	if len(components) == 0 {
		return nil, errors.New("license inventory is empty")
	}
	return components, nil
}

func sourceText(source string) (string, error) {
	switch source {
	case "icons":
		notices, err := icons.NoticesChecked()
		if err != nil {
			return "", err
		}
		var text strings.Builder
		for _, name := range []string{"UPSTREAM", "LICENSE", "FEATHER-LICENSE"} {
			value := notices[name]
			if strings.TrimSpace(value) == "" {
				return "", fmt.Errorf("embedded icon notice %s is empty", name)
			}
			text.WriteString(value)
			text.WriteByte('\n')
		}
		return text.String(), nil
	case "themes":
		data, err := fs.ReadFile(themes.Source, "bundled/LICENSE")
		return string(data), err
	case "theme-provenance":
		data, err := fs.ReadFile(themes.Source, "bundled/manifest.json")
		return string(data), err
	default:
		return "", fmt.Errorf("unknown embedded source %q", source)
	}
}
