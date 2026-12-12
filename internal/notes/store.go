package notes

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"runix/internal/datadb"
	"runix/internal/media"
)

// Change is a payload-free post-commit note publication.
type Change struct {
	ID       string
	Revision int64
	Kind     string
}

// Note is the authoritative Markdown record and its derived metadata.
type Note struct {
	ID, Content, Title   string
	CreatedMS, UpdatedMS int64
	DeletedMS            sql.NullInt64
	Revision             int64
}

// Store borrows the common DATA owner.
type Store struct {
	data      *datadb.Store
	media     *media.Store
	changed   func(Change)
	editorsMu sync.Mutex
	editors   *Editors
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// NewID returns a random RFC 4122 UUIDv4.
func NewID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate note ID: %w", err)
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	encoded := make([]byte, 36)
	hex.Encode(encoded[0:8], raw[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], raw[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], raw[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], raw[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], raw[10:16])
	return string(encoded), nil
}

// Open validates the borrowed owner without retaining a SQL handle.
func Open(ctx context.Context, data *datadb.Store, changed func(Change)) (*Store, error) {
	if data == nil {
		return nil, errors.New("notes require DATA storage")
	}
	if err := data.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id FROM notes LIMIT 0")
		if err != nil {
			return err
		}
		return rows.Close()
	}); err != nil {
		return nil, fmt.Errorf("open notes storage: %w", err)
	}
	if err := data.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE notes SET title='Untitled Note' WHERE trim(title)=''`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE notes_search SET title='Untitled Note' WHERE trim(title)=''`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE notes_search_text SET title_norm='untitled note' WHERE title_norm=''`)
		return err
	}); err != nil {
		return nil, fmt.Errorf("migrate note titles: %w", err)
	}
	resources, err := media.Open(data)
	if err != nil {
		return nil, fmt.Errorf("open note media: %w", err)
	}
	return &Store{data: data, media: resources, changed: changed}, nil
}

// Get returns an active note. Deleted records are intentionally unavailable.
func (s *Store) Get(ctx context.Context, id string) (Note, error) {
	return s.get(ctx, id, false)
}

// GetDeleted returns a trashed note for restore or trash presentation.
func (s *Store) GetDeleted(ctx context.Context, id string) (Note, error) {
	return s.get(ctx, id, true)
}

func (s *Store) get(ctx context.Context, id string, deleted bool) (note Note, err error) {
	if !validID(id) {
		return Note{}, errors.New("invalid note ID")
	}
	err = s.data.Read(ctx, func(tx *sql.Tx) error {
		query := `SELECT id,content,title,created_ms,updated_ms,deleted_ms,revision ` +
			`FROM notes WHERE id=? AND deleted_ms IS `
		if deleted {
			query += "NOT NULL"
		} else {
			query += "NULL"
		}
		return scanNote(tx.QueryRowContext(ctx, query, id), &note)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Note{}, ErrNotFound
	}
	return note, err
}

// ErrNotFound identifies an absent or unavailable note.
var ErrNotFound = errors.New("note not found")

// ErrInvalidTitle identifies a missing or whitespace-only note title.
var ErrInvalidTitle = errors.New("note title must not be empty")

type ConflictError struct {
	ID               string
	Expected, Actual int64
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("note %s changed (expected revision %d, found %d)", e.ID, e.Expected, e.Actual)
}

func scanNote(row *sql.Row, note *Note) error {
	return row.Scan(
		&note.ID, &note.Content, &note.Title, &note.CreatedMS, &note.UpdatedMS, &note.DeletedMS, &note.Revision,
	)
}
func validID(id string) bool { return idPattern.MatchString(id) }
func (s *Store) publish(n Note, kind string) {
	if s.changed != nil {
		s.changed(Change{ID: n.ID, Revision: n.Revision, Kind: kind})
	}
}
func nowMS() int64 { return time.Now().UTC().UnixMilli() }

func nextUpdatedMS(ctx context.Context, tx *sql.Tx) (int64, error) {
	var latest int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(updated_ms),0) FROM notes`).Scan(&latest); err != nil {
		return 0, err
	}
	stamp := nowMS()
	if stamp <= latest {
		stamp = latest + 1
	}
	return stamp, nil
}
