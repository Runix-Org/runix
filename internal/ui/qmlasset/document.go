// Package qmlasset decodes the QML documents prepared by the build.
package qmlasset

import (
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

// MustDecode initializes a package document once, before any window is shown.
func MustDecode(name, compressed string) []byte {
	data, err := decode(strings.NewReader(compressed))
	if err != nil {
		panic(fmt.Errorf("decode embedded %s: %w", name, err))
	}
	return data
}

// ReadFile loads a shared component during engine setup.
func ReadFile(files fs.FS, name string) ([]byte, error) {
	file, err := files.Open(name + ".gz")
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return decode(file)
}

func decode(source io.Reader) ([]byte, error) {
	reader, err := gzip.NewReader(source)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}
