// Package querykey provides digest keys for exact normalized queries.
package querykey

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Key is a domain-separated digest of a normalized query.
type Key [32]byte

const domain = "runix/exact-query-preference/v1\x00"

// Normalize applies the search policy's NFC, lowercase, NFC and whitespace rules.
func Normalize(value string) string {
	value = norm.NFC.String(strings.Join(strings.Fields(value), " "))
	return norm.NFC.String(strings.ToLower(value))
}

// Prepare returns a key only for valid, non-empty normalized queries of at most 128 runes.
func Prepare(value string) (Key, bool) {
	if !utf8.ValidString(value) {
		return Key{}, false
	}
	normalized := Normalize(value)
	if normalized == "" || utf8.RuneCountInString(normalized) > 128 {
		return Key{}, false
	}
	hash := sha256.New()
	_, _ = hash.Write([]byte(domain))
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(normalized)))
	_, _ = hash.Write(length[:])
	_, _ = hash.Write([]byte(normalized))
	var key Key
	hash.Sum(key[:0])
	return key, true
}

// Valid reports whether the key is nonzero.
func (key Key) Valid() bool { return key != Key{} }
