package calculator

/*
#include <stdlib.h>
#include "loader.h"
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// RateSource describes a native libqalculate source and its current local data timestamp.
type RateSource struct {
	Index     int
	URL       string
	Path      string
	Timestamp int64
}

// RateDownload is a validated response staged for native cache replacement.
type RateDownload struct {
	Source   RateSource
	Data     []byte
	Modified time.Time
}

// RateCommit reports a source whose cache was replaced and native rates reloaded.
type RateCommit struct {
	Index     int
	QuoteTime time.Time
}

// CurrencySources returns an owned source snapshot while serializing access to Calculator.
func (r *Runtime) CurrencySources() ([]RateSource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.module == nil {
		if state := r.probeLocked(); state.Status != Available {
			return nil, errors.New(state.Detail)
		}
	}
	var native [4]C.runix_calculator_currency_source_info
	var count C.uint32_t
	if C.runix_loader_currency_sources(r.module, &native[0], 4, &count) != 0 {
		return nil, errors.New("could not read native currency sources")
	}
	defer C.runix_loader_currency_sources_release(r.module, &native[0], count)
	sources := make([]RateSource, 0, int(count))
	for i := 0; i < int(count); i++ {
		source := native[i]
		sources = append(sources, RateSource{
			Index: int(source.index), URL: C.GoString(source.url),
			Path: C.GoString(source.path), Timestamp: int64(source.timestamp),
		})
	}
	// Upstream assigns logical BYN source 4 to the local supplementary feed
	// when that feed contains BYN. Do not fetch the unused NBRB file then.
	if supplementarySuppliesBYN(sources) {
		for i, source := range sources {
			if source.Index == 4 {
				sources = append(sources[:i], sources[i+1:]...)
				break
			}
		}
	}
	return sources, nil
}

// CommitCurrency validates and stages payloads before serializing the native cache swap/reload.
func (r *Runtime) CommitCurrency(ctx context.Context, downloads []RateDownload) ([]RateCommit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sources, err := r.CurrencySources()
	if err != nil {
		return nil, err
	}
	staged := make([]stagedRateFile, 0, len(downloads))
	var joined error
	defer func() {
		for i := range staged {
			staged[i].discard()
		}
	}()
	for _, download := range downloads {
		if err := ctx.Err(); err != nil {
			return nil, errors.Join(joined, err)
		}
		matched := false
		for _, source := range sources {
			if source.Index == download.Source.Index && source.URL == download.Source.URL &&
				source.Path == download.Source.Path {
				matched = true
				break
			}
		}
		if !matched {
			joined = errors.Join(joined, fmt.Errorf(
				"currency source %d does not match the native source snapshot", download.Source.Index))
			continue
		}
		if err := validateRatePayload(download.Source.Index, download.Data); err != nil {
			joined = errors.Join(joined, fmt.Errorf("currency source %d: %w", download.Source.Index, err))
			continue
		}
		item, err := stageRateFile(download)
		if err != nil {
			joined = errors.Join(joined, fmt.Errorf("stage currency source %d: %w", download.Source.Index, err))
			continue
		}
		staged = append(staged, item)
	}
	if len(staged) == 0 {
		return nil, joined
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.Join(joined, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.module == nil {
		if state := r.probeLocked(); state.Status != Available {
			return nil, errors.Join(joined, errors.New(state.Detail))
		}
	}
	var current [4]C.runix_calculator_currency_source_info
	var currentCount C.uint32_t
	if C.runix_loader_currency_sources(r.module, &current[0], 4, &currentCount) != 0 {
		return nil, errors.Join(joined, errors.New("could not read native currency sources"))
	}
	defer C.runix_loader_currency_sources_release(r.module, &current[0], currentCount)
	committed := make([]int, 0, len(staged))
	backups := make([]rateFileBackup, 0, len(staged))
	for index := range staged {
		item := &staged[index]
		if err := ctx.Err(); err != nil {
			joined = errors.Join(joined, err)
			break
		}
		source := item.download.Source
		matched := false
		for j := 0; j < int(currentCount); j++ {
			native := current[j]
			if int(native.index) == source.Index && C.GoString(native.path) == source.Path &&
				C.GoString(native.url) == source.URL {
				matched = true
				break
			}
		}
		if !matched {
			joined = errors.Join(joined, fmt.Errorf(
				"currency source %d no longer matches the native source snapshot", source.Index))
			continue
		}
		backup, err := readRateFileAt(item.dirfd, item.baseName)
		if err != nil {
			joined = errors.Join(joined, err)
			continue
		}
		if err := item.install(); err != nil {
			joined = errors.Join(joined, err)
			continue
		}
		backups = append(backups, backup)
		committed = append(committed, index)
	}
	if len(committed) == 0 {
		return nil, joined
	}
	if err := ctx.Err(); err != nil {
		joined = errors.Join(joined, err, restoreRateFiles(staged, committed, backups))
		return nil, joined
	}
	if C.runix_loader_reload_currency_rates(r.module) != 0 {
		joined = errors.Join(joined, errors.New("native currency rates could not be reloaded"),
			restoreRateFiles(staged, committed, backups))
		if C.runix_loader_reload_currency_rates(r.module) != 0 {
			joined = errors.Join(joined,
				errors.New("native currency rates could not be reloaded after cache restoration"))
		}
		return nil, joined
	}
	bynFromSupplementary := supplementarySuppliesBYN(sources)
	commits := make([]RateCommit, 0, len(committed))
	for _, index := range committed {
		download := staged[index].download
		if download.Source.Index == 4 && bynFromSupplementary {
			continue
		}
		quote := rateQuoteDate(download.Source.Index, download.Data)
		if quote.IsZero() && !download.Modified.IsZero() {
			quote = download.Modified.UTC()
		}
		commits = append(commits, RateCommit{Index: download.Source.Index, QuoteTime: quote})
		if download.Source.Index == 3 && bynFromSupplementary {
			commits = append(commits, RateCommit{Index: 4, QuoteTime: quote})
		}
	}
	return commits, joined
}

func supplementarySuppliesBYN(sources []RateSource) bool {
	for _, source := range sources {
		if source.Index != 3 {
			continue
		}
		file, err := readRateFileAt(unix.AT_FDCWD, source.Path)
		if err != nil || !file.existed {
			return false
		}
		var document map[string]any
		decoder := json.NewDecoder(bytes.NewReader(file.data))
		decoder.UseNumber()
		if decoder.Decode(&document) != nil {
			return false
		}
		if rates, ok := document["eur"].(map[string]any); ok {
			return jsonPositiveRate(rates["byn"])
		}
		if rates, ok := document["rates"].([]any); ok {
			for _, entry := range rates {
				if fields, ok := entry.(map[string]any); ok && jsonString(fields["currency_code"]) == "BYN" {
					return jsonPositiveRate(fields["rate"])
				}
			}
		}
		for _, entry := range document {
			if fields, ok := entry.(map[string]any); ok && jsonString(fields["alphaCode"]) == "BYN" {
				return jsonPositiveRate(fields["rate"])
			}
		}
	}
	return false
}

type stagedRateFile struct {
	download RateDownload
	dirfd    int
	baseName string
	tempName string
}

func stageRateFile(download RateDownload) (stagedRateFile, error) {
	dirfd, err := openAbsoluteDirectory(filepath.Dir(download.Source.Path))
	if err != nil {
		return stagedRateFile{}, err
	}
	item := stagedRateFile{download: download, dirfd: dirfd, baseName: filepath.Base(download.Source.Path)}
	item.tempName = fmt.Sprintf(".runix-rates-%d-%d", os.Getpid(), cacheTempSequence.Add(1))
	staged := false
	defer func() {
		if !staged {
			item.discard()
		}
	}()
	const flags = unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(dirfd, item.tempName, flags, 0o600)
	if err != nil {
		return stagedRateFile{}, err
	}
	file := os.NewFile(uintptr(fd), item.tempName)
	defer file.Close()
	if _, writeErr := file.Write(download.Data); writeErr != nil {
		return stagedRateFile{}, writeErr
	}
	if syncErr := file.Sync(); syncErr != nil {
		return stagedRateFile{}, syncErr
	}
	if closeErr := file.Close(); closeErr != nil {
		return stagedRateFile{}, closeErr
	}
	staged = true
	return item, nil
}

func (item *stagedRateFile) install() error {
	return unix.Renameat(item.dirfd, item.tempName, item.dirfd, item.baseName)
}

func (item *stagedRateFile) discard() {
	if item.dirfd < 0 {
		return
	}
	if item.tempName != "" {
		_ = unix.Unlinkat(item.dirfd, item.tempName, 0)
	}
	_ = unix.Close(item.dirfd)
	item.dirfd = -1
}

type rateFileBackup struct {
	data    []byte
	existed bool
}

func readRateFileAt(dirfd int, name string) (rateFileBackup, error) {
	fd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return rateFileBackup{}, nil
	}
	if err != nil {
		return rateFileBackup{}, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var stat unix.Stat_t
	if statErr := unix.Fstat(fd, &stat); statErr != nil {
		return rateFileBackup{}, statErr
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || int(stat.Uid) != os.Geteuid() || stat.Size > 1<<20 {
		return rateFileBackup{}, errors.New("native rate cache is not a user-owned regular file within the size limit")
	}
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return rateFileBackup{}, err
	}
	if len(data) > 1<<20 {
		return rateFileBackup{}, errors.New("native rate cache exceeds the size limit")
	}
	return rateFileBackup{data: data, existed: true}, nil
}

func restoreRateFiles(staged []stagedRateFile, committed []int, backups []rateFileBackup) error {
	var joined error
	for i := len(committed) - 1; i >= 0; i-- {
		item := staged[committed[i]]
		backup := backups[i]
		if !backup.existed {
			if err := unix.Unlinkat(item.dirfd, item.baseName, 0); err != nil && !errors.Is(err, unix.ENOENT) {
				joined = errors.Join(joined, err)
			}
			continue
		}
		name := fmt.Sprintf(".runix-restore-%d-%d", os.Getpid(), cacheTempSequence.Add(1))
		const flags = unix.O_WRONLY | unix.O_CREAT | unix.O_EXCL | unix.O_NOFOLLOW | unix.O_CLOEXEC
		fd, err := unix.Openat(item.dirfd, name, flags, 0o600)
		if err != nil {
			joined = errors.Join(joined, err)
			continue
		}
		file := os.NewFile(uintptr(fd), name)
		_, writeErr := file.Write(backup.data)
		syncErr := file.Sync()
		closeErr := file.Close()
		if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
			_ = unix.Unlinkat(item.dirfd, name, 0)
			joined = errors.Join(joined, err)
			continue
		}
		if err := unix.Renameat(item.dirfd, name, item.dirfd, item.baseName); err != nil {
			_ = unix.Unlinkat(item.dirfd, name, 0)
			joined = errors.Join(joined, err)
		}
	}
	return joined
}

func validateRatePayload(index int, data []byte) error {
	if len(data) == 0 || len(data) > 1<<20 {
		return errors.New("rate payload is empty or too large")
	}
	switch index {
	case 1:
		var document struct {
			XMLName xml.Name
			Cubes   []struct {
				Time  string `xml:"time,attr"`
				Rates []struct {
					Currency string `xml:"currency,attr"`
					Rate     string `xml:"rate,attr"`
				} `xml:"Cube"`
			} `xml:"Cube>Cube"`
		}
		decodeErr := xml.Unmarshal(data, &document)
		if decodeErr != nil || document.XMLName.Local != "Envelope" || len(document.Cubes) == 0 {
			return errors.New("invalid ECB rate XML")
		}
		if parseRateDate(document.Cubes[0].Time).IsZero() {
			return errors.New("ECB rates have no valid quote date")
		}
		if len(document.Cubes[0].Rates) == 0 {
			return errors.New("ECB rates are empty")
		}
		for _, rate := range document.Cubes[0].Rates {
			if !validCurrencyCode(rate.Currency) || !validPositiveRate(rate.Rate) {
				return errors.New("ECB rates contain an invalid currency or rate")
			}
		}
		return nil
	case 2, 3, 4:
		var document any
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err := decoder.Decode(&document); err != nil {
			return errors.New("invalid rate JSON")
		}
		if decoder.Decode(new(any)) != io.EOF {
			return errors.New("rate JSON has trailing data")
		}
		if index == 2 && validCoinbaseRate(document) {
			return nil
		}
		if index == 3 && validRatesDocument(document) {
			return nil
		}
		if index == 4 && validBelarusRate(document) {
			return nil
		}
	default:
		return errors.New("unknown native currency source")
	}
	return errors.New("rate payload has no valid native currency rates")
}

// Codes are syntax, not a second currency catalog. Native definitions decide
// which codes are supported and which source supplies their relations.
func validCurrencyCode(value string) bool {
	if len(value) != 3 {
		return false
	}
	for i := range value {
		c := value[i]
		if (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

func validPositiveRate(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	dots := 0
	nonzero := false
	for i := range value {
		c := value[i]
		if c == '.' {
			dots++
			if dots > 1 {
				return false
			}
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
		if c != '0' {
			nonzero = true
		}
	}
	return nonzero
}

func jsonString(value any) string {
	text, _ := value.(string)
	return text
}

func jsonPositiveRate(value any) bool {
	switch rate := value.(type) {
	case json.Number:
		return validPositiveRate(string(rate))
	case string:
		return validPositiveRate(rate)
	default:
		return false
	}
}

func validCoinbaseRate(value any) bool {
	document, ok := value.(map[string]any)
	if !ok {
		return false
	}
	data, ok := document["data"].(map[string]any)
	return ok && validPositiveRate(jsonString(data["amount"])) && jsonString(data["currency"]) == "EUR"
}

func validRatesDocument(value any) bool {
	document, ok := value.(map[string]any)
	if !ok {
		return false
	}
	if eur, exists := document["eur"]; exists {
		rates, ok := eur.(map[string]any)
		if !ok || !jsonPositiveRate(rates["eur"]) {
			return false
		}
		count := 0
		for code, rate := range rates {
			if !validCurrencyCode(code) {
				continue
			}
			if !jsonPositiveRate(rate) {
				return false
			}
			count++
		}
		return count > 1
	}
	if rates, exists := document["rates"]; exists {
		if jsonString(document["baseCurrency"]) != "EUR" {
			return false
		}
		entries, ok := rates.([]any)
		if !ok || len(entries) == 0 {
			return false
		}
		for _, entry := range entries {
			fields, ok := entry.(map[string]any)
			if !ok || !validCurrencyCode(jsonString(fields["currency_code"])) || !jsonPositiveRate(fields["rate"]) {
				return false
			}
		}
		return true
	}
	if len(document) == 0 {
		return false
	}
	for code, entry := range document {
		fields, ok := entry.(map[string]any)
		if !validCurrencyCode(code) || !ok || !validCurrencyCode(jsonString(fields["alphaCode"])) ||
			!jsonPositiveRate(fields["rate"]) {
			return false
		}
	}
	return true
}

func validBelarusRate(value any) bool {
	entries, ok := value.([]any)
	if !ok || len(entries) != 1 {
		return false
	}
	fields, ok := entries[0].(map[string]any)
	return ok && jsonString(fields["Cur_Abbreviation"]) == "EUR" && jsonPositiveRate(fields["Cur_OfficialRate"])
}

func rateQuoteDate(index int, data []byte) time.Time {
	if index == 1 {
		var document struct {
			Cubes []struct {
				Time string `xml:"time,attr"`
			} `xml:"Cube>Cube"`
		}
		if xml.Unmarshal(data, &document) == nil && len(document.Cubes) > 0 {
			return parseRateDate(document.Cubes[0].Time)
		}
		return time.Time{}
	}
	var document any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&document) != nil {
		return time.Time{}
	}
	return findRateDate(document)
}

func findRateDate(value any) time.Time {
	switch item := value.(type) {
	case map[string]any:
		for _, key := range []string{"date", "Date", "time", "timestamp"} {
			if text, ok := item[key].(string); ok {
				if parsed := parseRateDate(text); !parsed.IsZero() {
					return parsed
				}
			}
		}
		for _, child := range item {
			if parsed := findRateDate(child); !parsed.IsZero() {
				return parsed
			}
		}
	case []any:
		for _, child := range item {
			if parsed := findRateDate(child); !parsed.IsZero() {
				return parsed
			}
		}
	}
	return time.Time{}
}

func parseRateDate(value string) time.Time {
	for _, layout := range []string{
		time.DateOnly, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05",
		time.RFC1123, time.RFC1123Z,
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}
