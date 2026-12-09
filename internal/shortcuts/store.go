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
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
	"runix/internal/datadb"
)

var (
	ErrClosed        = errors.New("shortcut store is closed")
	ErrValidation    = errors.New("invalid shortcut")
	ErrDuplicateName = errors.New("shortcut name already exists")
	ErrUnavailable   = errors.New("shortcut storage is unavailable")
	ErrConflict      = errors.New("shortcut was changed or removed")
)

// Shortcut is an owned value. Revision must be retained when editing or deleting.
type Shortcut struct {
	ID          string
	GroupID     string
	Revision    int64
	Name        string
	URL         string
	Description string
	BrowserID   string
	Private     bool
}

// Store borrows the shared DATA owner; its creator owns connection shutdown.
type Store struct {
	owner *datadb.Store
}

func Open(ctx context.Context, owner *datadb.Store) (*Store, error) {
	store := &Store{owner: owner}
	if _, err := store.Load(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *Store) Load(ctx context.Context) ([]Shortcut, error) {
	snapshot, err := s.LoadSnapshot(ctx)
	return snapshot.Shortcuts, err
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func load(ctx context.Context, db queryer) (items []Shortcut, err error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id,revision,name,name_key,url,description,browser_id,private,group_id FROM shortcuts ORDER BY name_key`)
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
			&item.URL, &item.Description, &item.BrowserID, &private, &item.GroupID); err != nil {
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
	if fields&invalidGroup != 0 {
		result["storage"] = "Select a valid shortcut group."
	}
	return result
}

type validationField uint8

const (
	invalidName validationField = 1 << iota
	invalidURL
	invalidDescription
	invalidBrowser
	invalidGroup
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
	if item.GroupID == "" || !utf8.ValidString(item.GroupID) || hasLineOrControl(item.GroupID) ||
		strings.TrimSpace(item.GroupID) != item.GroupID {
		fields |= invalidGroup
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
	result, _, err := s.mutateSnapshot(ctx, createMutation, item)
	return result, err
}

func (s *Store) Update(ctx context.Context, item Shortcut) (Shortcut, error) {
	result, _, err := s.mutateSnapshot(ctx, updateMutation, item)
	return result, err
}

func (s *Store) Delete(ctx context.Context, id string, revision int64) error {
	_, _, err := s.mutateSnapshot(ctx, deleteMutation, Shortcut{ID: id, Revision: revision})
	return err
}

func (s *Store) mutateSnapshot(ctx context.Context, operation mutation, item Shortcut) (Shortcut, Snapshot, error) {
	var key string
	var err error
	if operation != deleteMutation {
		item, key, err = validate(item)
		if err != nil {
			return Shortcut{}, Snapshot{}, err
		}
	}
	if operation == createMutation {
		item.ID, item.Revision = rand.Text(), 1
	} else if item.ID == "" || item.Revision < 1 || item.Revision == math.MaxInt64 {
		return Shortcut{}, Snapshot{}, ErrConflict
	}
	var snapshot Snapshot
	err = s.owner.Write(ctx, func(tx *sql.Tx) error {
		switch operation {
		case createMutation:
			_, err = tx.ExecContext(ctx,
				`INSERT INTO shortcuts(id,revision,name,name_key,url,description,browser_id,private,group_id)
				VALUES(?,?,?,?,?,?,?,?,?)`, item.ID, item.Revision, item.Name, key,
				item.URL, item.Description, item.BrowserID, item.Private, item.GroupID)
		case updateMutation:
			result, writeErr := tx.ExecContext(ctx, `UPDATE shortcuts SET revision=revision+1,
				name=?,name_key=?,url=?,description=?,browser_id=?,private=?,group_id=? WHERE id=? AND revision=?`,
				item.Name, key, item.URL, item.Description, item.BrowserID, item.Private,
				item.GroupID, item.ID, item.Revision)
			err = changed(result, writeErr)
			item.Revision++
		case deleteMutation:
			result, writeErr := tx.ExecContext(ctx,
				"DELETE FROM shortcuts WHERE id=? AND revision=?", item.ID, item.Revision)
			err = changed(result, writeErr)
		default:
			return ErrValidation
		}
		if err != nil {
			return err
		}
		snapshot, err = loadSnapshot(ctx, tx)
		return err
	})
	if err != nil {
		return Shortcut{}, Snapshot{}, mutationError("save shortcut", err)
	}
	return item, snapshot, nil
}

func changed(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func mutationError(operation string, err error) error {
	if errors.Is(err, datadb.ErrClosed) {
		return errors.Join(ErrClosed, err)
	}
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrValidation) {
		return err
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == 2067 { // SQLITE_CONSTRAINT_UNIQUE: name_key.
		return ErrDuplicateName
	}
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == 787 { // SQLITE_CONSTRAINT_FOREIGNKEY.
		return errors.Join(ErrValidation, err)
	}
	return fmt.Errorf("%w: %s: %w", ErrUnavailable, operation, err)
}
