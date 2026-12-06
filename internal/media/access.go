package media

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"runix/internal/datadb"
)

var ErrNotFound = errors.New("media attachment not found")

func (s *Store) Resolve(ctx context.Context, noteID, attachmentID string) (Object, error) {
	var o Object
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		var digest []byte
		err := tx.QueryRowContext(ctx,
			`SELECT o.id,o.sha256,o.format,o.width,o.height,o.size_bytes,o.created_ms `+
				`FROM note_attachments a JOIN media_objects o ON o.id=a.media_id WHERE a.note_id=? AND a.id=?`,
			noteID, attachmentID).
			Scan(&o.ID, &digest, &o.Format, &o.Width, &o.Height, &o.SizeBytes, &o.CreatedMS)
		if err == nil {
			o.SHA256 = hex.EncodeToString(digest)
		}
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Object{}, ErrNotFound
	}
	return o, err
}

// List returns owner-scoped metadata without reading payload BLOBs.
func (s *Store) List(ctx context.Context, noteID string) ([]Object, error) {
	out := make([]Object, 0)
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT o.id,o.sha256,o.format,o.width,o.height,o.size_bytes,o.created_ms `+
				`FROM note_attachments a JOIN media_objects o ON o.id=a.media_id `+
				`WHERE a.note_id=? ORDER BY a.created_ms,a.id`, noteID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var o Object
			var digest []byte
			if err = rows.Scan(&o.ID, &digest, &o.Format, &o.Width, &o.Height, &o.SizeBytes, &o.CreatedMS); err != nil {
				return err
			}
			o.SHA256 = hex.EncodeToString(digest)
			out = append(out, o)
		}
		return rows.Err()
	})
	return out, err
}

// Read returns original bytes and an idempotent release function for its in-flight hold.
func (s *Store) Read(ctx context.Context, noteID, attachmentID string) ([]byte, func(), error) {
	r := s.runtime
	var payload []byte
	var mediaID string
	held := false
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`SELECT media_id FROM note_attachments WHERE note_id=? AND id=?`, noteID, attachmentID).
			Scan(&mediaID); err != nil {
			return err
		}
		r.Mu.Lock()
		if r.HoldCount >= MaxLiveHolds {
			r.Mu.Unlock()
			return ErrHoldLimit
		}
		r.Holds[mediaID]++
		r.HoldCount++
		held = true
		r.Mu.Unlock()
		if err := tx.QueryRowContext(ctx,
			`SELECT payload FROM media_blobs WHERE media_id=?`, mediaID).Scan(&payload); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if held {
			releaseMediaHold(r, mediaID)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	var once sync.Once
	return payload, func() { once.Do(func() { releaseMediaHold(r, mediaID) }) }, nil
}

func releaseMediaHold(r *datadb.MediaRuntime, id string) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	r.Holds[id]--
	if r.Holds[id] <= 0 {
		delete(r.Holds, id)
	}
	r.HoldCount--
}

// NoteHold retains every relation of a note, including links attached during the session.
type NoteHold struct {
	owner    *Store
	noteID   string
	released bool
}

// HoldNote retains every relation of this note, including links attached during the session.
func (s *Store) HoldNote(ctx context.Context, noteID string) (*NoteHold, error) {
	r := s.runtime
	held := false
	err := s.data.Read(ctx, func(tx *sql.Tx) error {
		r.Mu.Lock()
		defer r.Mu.Unlock()
		if r.HoldCount >= MaxLiveHolds {
			return ErrHoldLimit
		}
		r.NoteHolds[noteID]++
		r.HoldCount++
		held = true
		return nil
	})
	if err != nil {
		if held {
			r.Mu.Lock()
			r.NoteHolds[noteID]--
			r.HoldCount--
			r.Mu.Unlock()
		}
		return nil, err
	}
	return &NoteHold{owner: s, noteID: noteID}, nil
}

// Release releases one hold through the same all-or-nothing transaction used for batches.
func (h *NoteHold) Release() error {
	if h == nil || h.owner == nil {
		return errors.New("invalid media note hold")
	}
	return h.owner.ReleaseNoteHolds(context.Background(), h)
}

// ReleaseNoteHolds marks detached relations for every hold in one DATA transaction.
func (s *Store) ReleaseNoteHolds(ctx context.Context, holds ...*NoteHold) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if len(holds) > MaxLiveHolds {
		return ErrHoldLimit
	}
	for _, hold := range holds {
		if hold == nil || hold.owner == nil || hold.owner.runtime != s.runtime {
			return errors.New("invalid or foreign media note hold")
		}
	}
	select {
	case s.runtime.NoteReleaseGate <- struct{}{}:
		defer func() { <-s.runtime.NoteReleaseGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, hold := range holds {
		for _, prior := range holds[:i] {
			if prior == hold {
				return errors.New("duplicate media note hold")
			}
		}
	}
	active := false
	for _, hold := range holds {
		if !hold.released {
			active = true
			break
		}
	}
	if !active {
		return nil
	}
	stamp := time.Now().UnixMilli()
	err := s.data.Write(ctx, func(tx *sql.Tx) error {
		for _, hold := range holds {
			if hold.released {
				continue
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE note_attachments SET detached_ms=MAX(COALESCE(detached_ms,0),?) `+
					`WHERE note_id=? AND detached_ms IS NOT NULL`, stamp, hold.noteID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	r := s.runtime
	r.Mu.Lock()
	defer r.Mu.Unlock()
	for _, hold := range holds {
		if hold.released {
			continue
		}
		r.NoteHolds[hold.noteID]--
		if r.NoteHolds[hold.noteID] <= 0 {
			delete(r.NoteHolds, hold.noteID)
		}
		r.HoldCount--
		hold.released = true
	}
	return nil
}

type CollectionResult struct {
	Attachments int
	Objects     int
	Bytes       int64
	Deferred    bool
}

// CollectUnused collects a caller-selected bounded batch and returns object/link counts.
func (s *Store) CollectUnused(ctx context.Context, nowMS int64, attachmentLimit, objectLimit int) (int, int, error) {
	result, err := s.collect(ctx, nowMS, false, attachmentLimit, objectLimit)
	return result.Attachments, result.Objects, err
}

// Collect removes eligible unused media in one bounded maintenance transaction.
func (s *Store) Collect(ctx context.Context, nowMS int64, background bool) (CollectionResult, error) {
	return s.collect(ctx, nowMS, background, GCAttachmentBatch, GCObjectBatch)
}

func (s *Store) collect(
	ctx context.Context, nowMS int64, background bool, attachmentLimit, objectLimit int,
) (CollectionResult, error) {
	if attachmentLimit <= 0 || attachmentLimit > GCAttachmentBatch {
		attachmentLimit = GCAttachmentBatch
	}
	if objectLimit <= 0 || objectLimit > GCObjectBatch {
		objectLimit = GCObjectBatch
	}
	var result CollectionResult
	collectTx := func(tx *sql.Tx) error {
		if err := validateMediaOwners(ctx, tx); err != nil {
			return err
		}
		if err := validateMediaSchema(ctx, tx); err != nil {
			return err
		}
		r := s.runtime
		r.Mu.Lock()
		defer r.Mu.Unlock()
		conditions := make([]string, 0, 2)
		args := []any{nowMS - int64(DetachedGrace/time.Millisecond)}
		if len(r.NoteHolds) > 0 {
			conditions = append(conditions, "note_id NOT IN ("+sqlPlaceholders(len(r.NoteHolds))+")")
			for id := range r.NoteHolds {
				args = append(args, id)
			}
		}
		if len(r.Holds) > 0 {
			conditions = append(conditions, "media_id NOT IN ("+sqlPlaceholders(len(r.Holds))+")")
			for id := range r.Holds {
				args = append(args, id)
			}
		}
		where := ""
		if len(conditions) > 0 {
			where = " AND " + strings.Join(conditions, " AND ")
		}
		args = append(args, attachmentLimit)
		query := `SELECT id,media_id,note_id FROM note_attachments WHERE detached_ms IS NOT NULL ` +
			`AND detached_ms<=? AND EXISTS(SELECT 1 FROM notes WHERE notes.id=note_attachments.note_id ` +
			`AND notes.deleted_ms IS NULL)` + where + ` ORDER BY detached_ms,id LIMIT ?`
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		type link struct{ id, media, note string }
		links := make([]link, 0)
		for rows.Next() {
			var l link
			if err = rows.Scan(&l.id, &l.media, &l.note); err != nil {
				rows.Close()
				return err
			}
			links = append(links, l)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, l := range links {
			if _, err = tx.ExecContext(ctx,
				`DELETE FROM note_attachments WHERE id=? AND detached_ms IS NOT NULL`, l.id); err != nil {
				return err
			}
			result.Attachments++
		}
		objectArgs := make([]any, 0, len(r.Holds)+1)
		objectWhere := ""
		if len(r.Holds) > 0 {
			objectWhere = " AND id NOT IN (" + sqlPlaceholders(len(r.Holds)) + ")"
			for id := range r.Holds {
				objectArgs = append(objectArgs, id)
			}
		}
		objectArgs = append(objectArgs, objectLimit)
		rows, err = tx.QueryContext(ctx,
			`SELECT id,size_bytes FROM media_objects WHERE NOT EXISTS(`+
				`SELECT 1 FROM note_attachments a WHERE a.media_id=media_objects.id)`+objectWhere+` LIMIT ?`,
			objectArgs...)
		if err != nil {
			return err
		}
		type object struct {
			id   string
			size int64
		}
		ids := make([]object, 0)
		for rows.Next() {
			var item object
			if err = rows.Scan(&item.id, &item.size); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, item)
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, item := range ids {
			res, e := tx.ExecContext(ctx,
				`DELETE FROM media_objects WHERE id=? AND NOT EXISTS(`+
					`SELECT 1 FROM note_attachments a WHERE a.media_id=media_objects.id)`, item.id)
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n > 0 {
				result.Objects += int(n)
				result.Bytes += item.size
			}
		}
		return nil
	}
	var admitted bool
	var err error
	if background {
		admitted, err = s.data.BackgroundWrite(ctx, collectTx)
		if !admitted && err == nil {
			result.Deferred = true
		}
	} else {
		err = s.data.Write(ctx, collectTx)
	}
	if err != nil {
		return CollectionResult{}, err
	}
	return result, nil
}

func sqlPlaceholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
func validateMediaSchema(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []struct{ name, definition string }{
		{"media_objects", datadb.MediaObjectsTable},
		{"media_blobs", datadb.MediaBlobsTable},
		{"note_attachments", datadb.NoteAttachmentsTable},
	} {
		var got string
		if err := tx.QueryRowContext(ctx,
			`SELECT sql FROM sqlite_schema WHERE type='table' AND name=?`, table.name).Scan(&got); err != nil {
			return err
		}
		if got != table.definition {
			return fmt.Errorf("incompatible media schema table %s", table.name)
		}
	}
	return nil
}

func validateMediaOwners(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		names = append(names, name)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, name := range names {
		quoted := strings.ReplaceAll(name, `"`, `""`)
		fk, err := tx.QueryContext(ctx, fmt.Sprintf(`PRAGMA foreign_key_list("%s")`, quoted))
		if err != nil {
			return err
		}
		for fk.Next() {
			var id, seq int
			var table, from, to, onUpdate, onDelete, match string
			if err = fk.Scan(&id, &seq, &table, &from, &to, &onUpdate, &onDelete, &match); err != nil {
				fk.Close()
				return err
			}
			if (strings.EqualFold(table, "media_objects") || strings.EqualFold(table, "media_blobs") ||
				strings.EqualFold(table, "note_attachments")) &&
				!strings.EqualFold(name, "note_attachments") && !strings.EqualFold(name, "media_blobs") {
				fk.Close()
				return fmt.Errorf("unregistered media object owner: %s", name)
			}
		}
		err = fk.Err()
		fk.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
