// Package media stores immutable image payloads for owner-scoped note attachments.
package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"runix/internal/datadb"
)

const (
	MaxEncodedBytes      = 10 << 20
	MaxPixels            = 32_000_000
	MaxDecodedBytes      = 128 << 20
	MaxDecodeConcurrency = 2
	MaxStagedBytes       = 32 << 20
	MaxStagedItems       = 8
	MaxCacheBytes        = 64 << 20
	DetachedGrace        = 24 * time.Hour
	GCObjectBatch        = 64
	GCAttachmentBatch    = 128
	MaxLiveHolds         = 256
)

var (
	ErrInvalidPrepared = errors.New("invalid prepared media")
	ErrStagingFull     = errors.New("media staging capacity reached")
	ErrReleased        = errors.New("staged media was released")
	ErrForeignStaging  = errors.New("staged media belongs to another data owner")
	ErrHoldLimit       = errors.New("media hold capacity reached")
)

// Prepared is an immutable, size-checked byte payload and declared image metadata.
// This backend does not validate image codecs or prove the metadata matches the bytes.
type Prepared struct {
	payload       []byte
	format        string
	width, height int
}

func Prepare(encoded []byte, format string, width, height int) (Prepared, error) {
	if len(encoded) == 0 || len(encoded) > MaxEncodedBytes || format == "" ||
		width <= 0 || height <= 0 || width > MaxPixels/height {
		return Prepared{}, ErrInvalidPrepared
	}
	pixels := width * height
	if pixels > MaxPixels || int64(pixels)*4 > MaxDecodedBytes {
		return Prepared{}, ErrInvalidPrepared
	}
	return Prepared{payload: append([]byte(nil), encoded...), format: format, width: width, height: height}, nil
}

type (
	Object struct {
		ID            string
		SHA256        string
		Format        string
		Width, Height int
		SizeBytes     int64
		CreatedMS     int64
	}
	Store struct {
		data    *datadb.Store
		runtime *datadb.MediaRuntime
	}
	Staged struct {
		owner    *Store
		prepared Prepared
		released bool
		key      string
	}
)

func Open(data *datadb.Store) (*Store, error) {
	if data == nil || data.MediaAdmission() == nil {
		return nil, errors.New("media requires a data owner")
	}
	store := &Store{data: data, runtime: data.MediaAdmission()}
	ctx := context.Background()
	if err := data.Write(ctx, func(tx *sql.Tx) error {
		store.runtime.Mu.Lock()
		defer store.runtime.Mu.Unlock()
		if store.runtime.Recovered {
			return nil
		}
		_, err := tx.ExecContext(ctx,
			`UPDATE note_attachments SET detached_ms=MAX(detached_ms,?) WHERE detached_ms IS NOT NULL`,
			time.Now().UnixMilli())
		return err
	}); err != nil {
		return nil, err
	}
	store.runtime.Mu.Lock()
	store.runtime.Recovered = true
	store.runtime.Mu.Unlock()
	return store, nil
}

func (s *Store) Stage(ctx context.Context, prepared Prepared) (*Staged, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(prepared.payload) == 0 || len(prepared.payload) > MaxEncodedBytes {
		return nil, ErrInvalidPrepared
	}
	r := s.runtime
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if len(r.Staged) >= MaxStagedItems || r.StagedBytes+int64(len(prepared.payload)) > MaxStagedBytes {
		return nil, ErrStagingFull
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	r.Staged[id] = struct{}{}
	r.StagedBytes += int64(len(prepared.payload))
	return &Staged{owner: s, prepared: prepared, key: id}, nil
}

func (s *Staged) Release() {
	if s == nil || s.owner == nil {
		return
	}
	r := s.owner.runtime
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if s.released {
		return
	}
	s.released = true
	delete(r.Staged, s.key)
	r.StagedBytes -= int64(len(s.prepared.payload))
	s.prepared.payload = nil
}

// Bytes returns a private snapshot while staging admission is still held.
func (s *Staged) Bytes() ([]byte, error) {
	if s == nil || s.owner == nil {
		return nil, ErrReleased
	}
	r := s.owner.runtime
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if s.released {
		return nil, ErrReleased
	}
	return append([]byte(nil), s.prepared.payload...), nil
}

func (s *Store) PutStaged(ctx context.Context, tx *sql.Tx, staged *Staged) (Object, error) {
	if err := ctx.Err(); err != nil {
		return Object{}, err
	}
	if staged == nil || staged.owner == nil || staged.owner.runtime != s.runtime {
		return Object{}, ErrForeignStaging
	}
	r := s.runtime
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if staged.released {
		return Object{}, ErrReleased
	}
	return s.putOrReuse(ctx, tx, staged.prepared)
}

func (s *Store) PutOrReuse(ctx context.Context, tx *sql.Tx, prepared Prepared) (Object, error) {
	if err := ctx.Err(); err != nil {
		return Object{}, err
	}
	if len(prepared.payload) == 0 || len(prepared.payload) > MaxEncodedBytes {
		return Object{}, ErrInvalidPrepared
	}
	return s.putOrReuse(ctx, tx, prepared)
}

func (s *Store) putOrReuse(ctx context.Context, tx *sql.Tx, p Prepared) (Object, error) {
	sum := sha256.Sum256(p.payload)
	var out Object
	err := tx.QueryRowContext(ctx,
		`SELECT id,format,width,height,size_bytes,created_ms FROM media_objects WHERE sha256=?`, sum[:]).
		Scan(&out.ID, &out.Format, &out.Width, &out.Height, &out.SizeBytes, &out.CreatedMS)
	if err == nil {
		if out.SizeBytes != int64(len(p.payload)) || out.Format != p.format ||
			out.Width != p.width || out.Height != p.height {
			return Object{}, errors.New("media digest metadata conflict")
		}
		out.SHA256 = hex.EncodeToString(sum[:])
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Object{}, err
	}
	id, err := randomID()
	if err != nil {
		return Object{}, err
	}
	now := time.Now().UnixMilli()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO media_objects(id,sha256,format,width,height,size_bytes,created_ms) VALUES(?,?,?,?,?,?,?)`,
		id, sum[:], p.format, p.width, p.height, len(p.payload), now)
	if err != nil {
		return Object{}, err
	}
	if _, err = tx.ExecContext(ctx,
		`INSERT INTO media_blobs(media_id,payload) VALUES(?,?)`, id, p.payload); err != nil {
		return Object{}, err
	}
	return Object{
		ID: id, SHA256: hex.EncodeToString(sum[:]), Format: p.format,
		Width: p.width, Height: p.height, SizeBytes: int64(len(p.payload)), CreatedMS: now,
	}, nil
}

func (s *Store) Attach(
	ctx context.Context, tx *sql.Tx, noteID, attachmentID, mediaID, filename string, nowMS int64,
) error {
	var name any
	if filename != "" {
		name = filename
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO note_attachments(id,note_id,media_id,filename,created_ms,detached_ms) VALUES(?,?,?,?,?,NULL)`,
		attachmentID, noteID, mediaID, name, nowMS)
	return err
}

func (s *Store) SyncNote(ctx context.Context, tx *sql.Tx, noteID string, attachmentIDs []string, nowMS int64) error {
	keep := make(map[string]struct{}, len(attachmentIDs))
	for _, id := range attachmentIDs {
		keep[id] = struct{}{}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,media_id FROM note_attachments WHERE note_id=?`, noteID)
	if err != nil {
		return err
	}
	type link struct{ id, media string }
	links := make([]link, 0)
	for rows.Next() {
		var v link
		if err = rows.Scan(&v.id, &v.media); err != nil {
			rows.Close()
			return err
		}
		links = append(links, v)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, v := range links {
		if _, ok := keep[v.id]; ok {
			_, err = tx.ExecContext(ctx,
				`UPDATE note_attachments SET detached_ms=NULL WHERE id=? AND note_id=?`, v.id, noteID)
		} else {
			_, err = tx.ExecContext(ctx,
				`UPDATE note_attachments SET detached_ms=COALESCE(detached_ms,?) WHERE id=? AND note_id=?`,
				nowMS, v.id, noteID)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DuplicateNote(
	ctx context.Context, tx *sql.Tx, sourceID, destID string, referencedIDs []string, nowMS int64,
) (map[string]string, error) {
	result := make(map[string]string)
	for _, old := range referencedIDs {
		if _, exists := result[old]; exists {
			continue
		}
		var mediaID string
		err := tx.QueryRowContext(ctx,
			`SELECT media_id FROM note_attachments WHERE id=? AND note_id=?`, old, sourceID).Scan(&mediaID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		id, err := randomID()
		if err != nil {
			return nil, err
		}
		if _, err = tx.ExecContext(ctx,
			`INSERT INTO note_attachments(id,note_id,media_id,filename,created_ms,detached_ms) `+
				`SELECT ?,?,media_id,filename,?,NULL FROM note_attachments WHERE id=? AND note_id=?`,
			id, destID, nowMS, old, sourceID); err != nil {
			return nil, err
		}
		result[old] = id
	}
	return result, nil
}

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
