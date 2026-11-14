// Package shortcuts stores user-authored shortcuts independently of application state.
package shortcuts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
)

const operationTimeout = 2 * time.Second

var (
	ErrClosed        = errors.New("shortcut store is closed")
	ErrValidation    = errors.New("invalid shortcut")
	ErrDuplicateName = errors.New("shortcut name already exists")
	ErrUnavailable   = errors.New("shortcut storage is unavailable")
	ErrConflict      = errors.New("shortcut was changed or removed")
)

// Environment is an explicit snapshot of the data-path inputs.
type Environment struct{ DataHome, Home string }

func (e Environment) Path() (string, error) {
	base := e.DataHome
	if !filepath.IsAbs(base) {
		if !filepath.IsAbs(e.Home) {
			return "", errors.New("shortcuts need an absolute XDG_DATA_HOME or HOME path")
		}
		base = filepath.Join(e.Home, ".local", "share")
	}
	return filepath.Join(base, "runix", "shortcuts.sqlite"), nil
}

// Shortcut is an owned value. Revision must be retained when editing or deleting.
type Shortcut struct {
	ID          string
	Revision    int64
	Name        string
	URL         string
	Description string
	BrowserID   string
	Private     bool
}

type Store struct {
	db     *sql.DB
	gate   chan struct{}
	closed bool
}

func Open(ctx context.Context, env Environment) (*Store, error) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := env.Path()
	if err != nil {
		return nil, fmt.Errorf("%w: resolve database path: %w", ErrUnavailable, err)
	}
	if err = prepareFile(path); err != nil {
		return nil, fmt.Errorf("%w: prepare database: %w", ErrUnavailable, err)
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{"mode": {"rw"}, "_busy_timeout": {"1000"}, "_txlock": {"immediate"}}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("%w: open database: %w", ErrUnavailable, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err = initialize(ctx, db); err != nil {
		return nil, errors.Join(fmt.Errorf("%w: initialize database: %w", ErrUnavailable, err), db.Close())
	}
	return &Store{db: db, gate: make(chan struct{}, 1)}, nil
}

func prepareFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// #nosec G304 G703 -- Caller-owned path; reject final symlinks and inspect FIFOs without blocking.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	info, statErr := f.Stat()
	closeErr := f.Close()
	if statErr != nil {
		return errors.Join(statErr, closeErr)
	}
	if !info.Mode().IsRegular() {
		return errors.Join(errors.New("database must be a regular file"), closeErr)
	}
	return closeErr
}

const createTable = `CREATE TABLE shortcuts (
 id TEXT PRIMARY KEY NOT NULL,
 revision INTEGER NOT NULL CHECK(revision > 0),
 name TEXT NOT NULL,
 name_key TEXT NOT NULL UNIQUE,
 url TEXT NOT NULL,
 description TEXT NOT NULL,
 browser_id TEXT NOT NULL,
 private INTEGER NOT NULL CHECK(private IN (0,1))
) STRICT`

func initialize(ctx context.Context, db *sql.DB) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	var version int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != 0 && version != 1 {
		return fmt.Errorf("unsupported shortcuts schema version %d", version)
	}
	var objects int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'
		AND (name != 'shortcuts' OR type != 'table')`).Scan(&objects); err != nil {
		return err
	}
	if objects != 0 {
		return errors.New("shortcuts database contains unsupported schema objects")
	}
	var tableCount int
	if err = tx.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_schema WHERE name='shortcuts' AND type='table'",
	).Scan(&tableCount); err != nil {
		return err
	}
	if version == 0 {
		if tableCount != 0 {
			return errors.New("unversioned shortcuts schema is not supported")
		}
		if _, err = tx.ExecContext(ctx, createTable); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "PRAGMA user_version = 1"); err != nil {
			return err
		}
	} else if tableCount != 1 {
		return errors.New("shortcuts schema is missing its table")
	}
	if err = validateSchema(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func validateSchema(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_schema WHERE name='shortcuts' AND type='table'",
	).Scan(&definition); err != nil {
		return err
	}
	if definition != createTable {
		return errors.New("shortcuts database has an incompatible table")
	}
	_, err := load(ctx, tx)
	return err
}

func (s *Store) acquire(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s.gate
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func bounded(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, operationTimeout)
}

func (s *Store) Load(ctx context.Context) ([]Shortcut, error) {
	ctx, cancel := bounded(ctx)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil, ErrClosed
	}
	items, err := load(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("%w: load: %w", ErrUnavailable, err)
	}
	return items, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func load(ctx context.Context, db queryer) (items []Shortcut, err error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id,revision,name,name_key,url,description,browser_id,private FROM shortcuts ORDER BY name_key`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	items = make([]Shortcut, 0)
	for rows.Next() {
		var item Shortcut
		var private int
		var key string
		if err = rows.Scan(&item.ID, &item.Revision, &item.Name, &key,
			&item.URL, &item.Description, &item.BrowserID, &private); err != nil {
			return nil, err
		}
		item.Private = private == 1
		validated, expectedKey, validationErr := validate(item)
		if validationErr != nil || validated != item || expectedKey != key || item.ID == "" ||
			item.Revision < 1 || (private != 0 && private != 1) {
			return nil, errors.New("shortcuts database contains an invalid record")
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Validate returns field-oriented feedback using the persistent mutation rules.
// It does not change the supplied value.
func Validate(item Shortcut) map[string]string {
	fields := validationFields(item)
	if fields == 0 {
		return nil
	}
	result := make(map[string]string, 4)
	if fields&invalidName != 0 {
		result["name"] = "Enter a valid name."
	}
	if fields&invalidURL != 0 {
		result["url"] = "Enter a valid HTTP or HTTPS URL."
	}
	if fields&invalidDescription != 0 {
		result["description"] = "Description must be one line."
	}
	if fields&invalidBrowser != 0 {
		result["storage"] = "The selected browser is not valid."
	}
	return result
}

type validationField uint8

const (
	invalidName validationField = 1 << iota
	invalidURL
	invalidDescription
	invalidBrowser
)

func validate(item Shortcut) (Shortcut, string, error) {
	item.Name = strings.TrimSpace(item.Name)
	item.URL = strings.TrimSpace(item.URL)
	item.Description = strings.TrimSpace(item.Description)
	if validationFields(item) != 0 {
		return item, "", ErrValidation
	}
	folded := norm.NFC.String(cases.Fold().String(norm.NFC.String(item.Name)))
	return item, folded, nil
}

func validationFields(item Shortcut) validationField {
	item.Name = strings.TrimSpace(item.Name)
	item.URL = strings.TrimSpace(item.URL)
	item.Description = strings.TrimSpace(item.Description)
	var fields validationField
	if item.Name == "" || !utf8.ValidString(item.Name) || hasLineOrControl(item.Name) {
		fields |= invalidName
	}
	parsed, err := url.Parse(item.URL)
	if !utf8.ValidString(item.URL) || err != nil || parsed == nil ||
		(!strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https")) ||
		parsed.Host == "" || parsed.Hostname() == "" || hasLineOrControl(item.URL) ||
		strings.ContainsFunc(item.URL, unicode.IsSpace) {
		fields |= invalidURL
	}
	if !utf8.ValidString(item.Description) || hasLineOrControl(item.Description) {
		fields |= invalidDescription
	}
	if !utf8.ValidString(item.BrowserID) || strings.TrimSpace(item.BrowserID) != item.BrowserID ||
		hasLineOrControl(item.BrowserID) {
		fields |= invalidBrowser
	}
	return fields
}

func hasLineOrControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return true
		}
	}
	return false
}

func (s *Store) Create(ctx context.Context, item Shortcut) (Shortcut, error) {
	item, key, err := validate(item)
	if err != nil {
		return Shortcut{}, err
	}
	item.ID = rand.Text()
	item.Revision = 1
	ctx, cancel := bounded(ctx)
	defer cancel()
	if err = s.acquire(ctx); err != nil {
		return Shortcut{}, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return Shortcut{}, ErrClosed
	}
	private := 0
	if item.Private {
		private = 1
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO shortcuts(id,revision,name,name_key,url,description,browser_id,private)
		VALUES(?,?,?,?,?,?,?,?)`, item.ID, item.Revision, item.Name, key,
		item.URL, item.Description, item.BrowserID, private)
	if err != nil {
		return Shortcut{}, mutationError("create", err)
	}
	return item, nil
}

func (s *Store) Update(ctx context.Context, item Shortcut) (Shortcut, error) {
	item, key, err := validate(item)
	if err != nil {
		return Shortcut{}, err
	}
	if item.ID == "" || item.Revision < 1 || item.Revision == math.MaxInt64 {
		return Shortcut{}, ErrConflict
	}
	ctx, cancel := bounded(ctx)
	defer cancel()
	if err = s.acquire(ctx); err != nil {
		return Shortcut{}, err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return Shortcut{}, ErrClosed
	}
	private := 0
	if item.Private {
		private = 1
	}
	result, err := s.db.ExecContext(ctx, `UPDATE shortcuts SET revision=revision+1,
		name=?,name_key=?,url=?,description=?,browser_id=?,private=? WHERE id=? AND revision=?`,
		item.Name, key, item.URL, item.Description, item.BrowserID, private, item.ID, item.Revision)
	if err != nil {
		return Shortcut{}, mutationError("update", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return Shortcut{}, fmt.Errorf("%w: update result: %w", ErrUnavailable, err)
	}
	if n != 1 {
		return Shortcut{}, ErrConflict
	}
	item.Revision++
	return item, nil
}

func (s *Store) Delete(ctx context.Context, id string, revision int64) error {
	if id == "" || revision < 1 {
		return ErrConflict
	}
	ctx, cancel := bounded(ctx)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return ErrClosed
	}
	result, err := s.db.ExecContext(ctx, "DELETE FROM shortcuts WHERE id=? AND revision=?", id, revision)
	if err != nil {
		return fmt.Errorf("%w: delete: %w", ErrUnavailable, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%w: delete result: %w", ErrUnavailable, err)
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) Close(ctx context.Context) error {
	ctx, cancel := bounded(ctx)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer func() { <-s.gate }()
	if s.closed {
		return nil
	}
	s.closed = true
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("%w: close: %w", ErrUnavailable, err)
	}
	return nil
}

func mutationError(operation string, err error) error {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == 2067 { // SQLITE_CONSTRAINT_UNIQUE: name_key.
		return ErrDuplicateName
	}
	return fmt.Errorf("%w: %s: %w", ErrUnavailable, operation, err)
}
