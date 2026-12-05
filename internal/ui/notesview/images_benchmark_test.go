package notesview

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"

	"runix/internal/datadb"
	"runix/internal/media"
	"runix/internal/notes"
	"runix/internal/ui/imageio"
)

// Measure the encoded admission boundary without committing binary fixtures or
// repeatedly decoding a full workload. Run with -benchtime=1x or another tiny count.
func BenchmarkImageInsert10MiB(b *testing.B) {
	var seed bytes.Buffer
	if err := png.Encode(&seed, image.NewNRGBA(image.Rect(0, 0, 64, 32))); err != nil {
		b.Fatal(err)
	}
	encoded := make([]byte, media.MaxEncodedBytes)
	prefix := seed.Len() - 12
	copy(encoded, seed.Bytes()[:prefix])
	chunkSize := len(encoded) - seed.Len() - 12
	if chunkSize < 0 || chunkSize > media.MaxEncodedBytes {
		panic("PNG ancillary chunk exceeds the encoded budget")
	}
	binary.BigEndian.PutUint32(encoded[prefix:], uint32(chunkSize))
	copy(encoded[prefix+4:], "ruNx")
	chunkEnd := prefix + 8 + chunkSize
	binary.BigEndian.PutUint32(encoded[chunkEnd:], crc32.ChecksumIEEE(encoded[prefix+4:chunkEnd]))
	copy(encoded[len(encoded)-12:], seed.Bytes()[prefix:])
	ctx := context.Background()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: b.TempDir()})
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if closeErr := data.Close(ctx); closeErr != nil {
			b.Error(closeErr)
		}
	}()
	store, err := notes.Open(ctx, data, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() {
		if closeErr := store.Editors().Shutdown(ctx); closeErr != nil {
			b.Error(closeErr)
		}
	}()
	b.SetBytes(int64(len(encoded)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		prepared, prepareErr := imageio.Prepare(ctx, encoded)
		if prepareErr != nil {
			b.Fatal(prepareErr)
		}
		staged, stageErr := store.StageImage(ctx, prepared)
		if stageErr != nil {
			b.Fatal(stageErr)
		}
		session, openErr := store.Editors().Open(ctx, "")
		if openErr != nil {
			staged.Release()
			b.Fatal(openErr)
		}
		operation, beginErr := session.BeginPreparation(ctx)
		if beginErr != nil {
			staged.Release()
			b.Fatal(beginErr)
		}
		id, idErr := notes.NewID()
		if idErr != nil {
			operation.Finish()
			staged.Release()
			b.Fatal(idErr)
		}
		if completeErr := operation.Complete("![Image](attachment://"+id+")",
			[]notes.PendingAttachment{{ID: id, Staged: staged}}); completeErr != nil {
			operation.Finish()
			staged.Release()
			b.Fatal(completeErr)
		}
		operation.Finish()
		if closeErr := session.Close(ctx, false); closeErr != nil {
			b.Fatal(closeErr)
		}
	}
}
