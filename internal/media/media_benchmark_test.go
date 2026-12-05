package media

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"runix/internal/datadb"
)

func BenchmarkPrepare1KiB(b *testing.B) {
	encoded := make([]byte, 1024)
	b.ReportAllocs()
	b.SetBytes(int64(len(encoded)))
	for b.Loop() {
		if _, err := Prepare(encoded, "png", 16, 16); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCollectUnusedBatch(b *testing.B) {
	ctx := context.Background()
	root := b.TempDir()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: filepath.Join(root, "data"), Home: root})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = data.Close(ctx) }()
	store, err := Open(data)
	if err != nil {
		b.Fatal(err)
	}
	prepared, err := Prepare([]byte("small benchmark image"), "png", 1, 1)
	if err != nil {
		b.Fatal(err)
	}
	gcTime := time.Now().Add(48 * time.Hour).UnixMilli()
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		noteID, attachmentID := fmt.Sprintf("bench-note-%d", i), fmt.Sprintf("bench-attachment-%d", i)
		err = data.Write(ctx, func(tx *sql.Tx) error {
			if _, insertErr := tx.ExecContext(ctx,
				`INSERT INTO notes(id,content,title,created_ms,updated_ms,revision) VALUES(?, '', 'bench', 1, 1, 1)`,
				noteID); insertErr != nil {
				return insertErr
			}
			object, putErr := store.PutOrReuse(ctx, tx, prepared)
			if putErr != nil {
				return putErr
			}
			if attachErr := store.Attach(ctx, tx, noteID, attachmentID, object.ID, "", 1); attachErr != nil {
				return attachErr
			}
			_, detachErr := tx.ExecContext(ctx, `UPDATE note_attachments SET detached_ms=? WHERE id=?`,
				gcTime-int64(48*time.Hour/time.Millisecond), attachmentID)
			return detachErr
		})
		if err != nil {
			b.Fatal(err)
		}
		if _, _, err = store.CollectUnused(ctx, gcTime, 1, 1); err != nil {
			b.Fatal(err)
		}
		i++
	}
}
