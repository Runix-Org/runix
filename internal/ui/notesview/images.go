package notesview

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"
	"runix/internal/media"
	"runix/internal/notes"
	"runix/internal/notifications"
	"runix/internal/ui/imageio"
	markdownview "runix/internal/ui/markdown"
)

type imageEdit struct {
	Operation uint64 `json:"operation"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Text      string `json:"text"`
}

type imageTarget struct {
	session        *notes.Session
	source         string
	sequence       uint64
	start, end     int
	prefix, suffix string
}

// sourceBoundary maps Qt's UTF-16 offsets without splitting a surrogate pair.
func sourceBoundary(source string, position int) (int, bool) {
	if position < 0 {
		return 0, false
	}
	units := 0
	for offset, r := range source {
		if units == position {
			return offset, true
		}
		units++
		if r > 0xffff {
			units++
		}
		if units > position {
			return 0, false
		}
	}
	return len(source), units == position
}

func (a *Adapter) imageTarget(c command) (*imageTarget, error) {
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s == nil || c.ID != a.state.ID || a.state.Busy || a.state.ImageBusy {
		return nil, errors.New("open an editable note before adding an image")
	}
	snap := s.Snapshot()
	start, validStart := sourceBoundary(snap.Content, c.Start)
	end, validEnd := sourceBoundary(snap.Content, c.End)
	if !validStart || !validEnd || end < start || !utf8.ValidString(snap.Content) {
		return nil, errors.New("the image insertion position is no longer available")
	}
	return &imageTarget{
		session: s, source: snap.Content, sequence: snap.Sequence,
		start: c.Start, end: c.End, prefix: snap.Content[:start], suffix: snap.Content[end:],
	}, nil
}

func (a *Adapter) imageCommand(c command) {
	if c.Action == "add-image" {
		target, err := a.imageTarget(c)
		if err != nil {
			a.imageError(err)
			return
		}
		a.openImageDialog(target)
		return
	}
	input, handled, err := readClipboardImage(c.Action == "paste-image")
	if err != nil {
		a.imageError(err)
		return
	}
	if !handled {
		// Ordinary text/URL/file-list paste stays native plain text.
		a.state.PasteTextSequence++
		a.publish()
		return
	}
	target, targetErr := a.imageTarget(c)
	if targetErr != nil {
		if input.bitmap != nil {
			input.bitmap.Delete()
		}
		a.imageError(targetErr)
		return
	}
	a.prepareImages(target, input)
}

func (a *Adapter) imageError(err error) {
	a.state.ImageError = errorText(err)
	a.publish()
}

func (a *Adapter) openImageDialog(target *imageTarget) {
	if a.imageDialog != nil {
		a.imageDialog.Delete()
	}
	dialog := qt.NewQFileDialog6(nil, "Add images to note", "", "PNG and JPEG images (*.png *.jpg *.jpeg)")
	runtime.SetFinalizer(dialog, nil)
	dialog.SetFileMode(qt.QFileDialog__ExistingFiles)
	dialog.SetAcceptMode(qt.QFileDialog__AcceptOpen)
	dialog.SetWindowModality(qt.ApplicationModal)
	dialog.OnFinished(func(result int) {
		if a.stopped.Load() {
			return
		}
		a.state.ImageBusy = false
		if result != int(qt.QDialog__Accepted) {
			a.publish()
			return
		}
		a.prepareImages(target, clipboardImage{files: dialog.SelectedFiles()})
	})
	dialog.WinId()
	dialog.WindowHandle().SetTransientParent(qt.QGuiApplication_FocusWindow())
	a.imageDialog = dialog
	a.state.ImageBusy = true
	a.state.ImageError = ""
	a.publish()
	dialog.Show()
}

func (a *Adapter) prepareImages(target *imageTarget, input clipboardImage) {
	if len(input.files) > 64 {
		if input.bitmap != nil {
			input.bitmap.Delete()
		}
		a.imageError(errors.New("select at most 64 files at once; no images were added"))
		return
	}
	a.mu.Lock()
	current := a.current
	a.mu.Unlock()
	if current != target.session || current.Snapshot().Sequence != target.sequence {
		if input.bitmap != nil {
			input.bitmap.Delete()
		}
		a.imageError(errors.New("the note changed; add the image again"))
		return
	}
	ctx, cancel := context.WithCancel(a.workCtx)
	preparation, err := current.BeginPreparation(ctx)
	if err != nil {
		cancel()
		if input.bitmap != nil {
			input.bitmap.Delete()
		}
		a.imageError(err)
		return
	}
	a.mu.Lock()
	a.imageCancel = cancel
	a.mu.Unlock()
	a.state.ImageBusy = true
	switch {
	case len(input.files) > 0:
		a.state.ImageInput = "file"
	case input.bitmap != nil:
		a.state.ImageInput = "bitmap"
	default:
		a.state.ImageInput = "encoded"
	}
	a.state.ImageError = ""
	a.publish()
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		if input.bitmap != nil {
			defer input.bitmap.Delete()
		}
		var pending []notes.PendingAttachment
		var source strings.Builder
		rejected := input.rejected
		admit := func(prepared media.Prepared, name string, prepareErr error) {
			if prepareErr != nil {
				rejected = append(rejected, name+": "+prepareErr.Error())
				return
			}
			staged, stageErr := a.store.StageImage(preparation.Context, prepared)
			if stageErr != nil {
				rejected = append(rejected, name+": "+stageErr.Error())
				return
			}
			id, idErr := notes.NewID()
			if idErr != nil {
				staged.Release()
				rejected = append(rejected, name+": "+idErr.Error())
				return
			}
			pending = append(pending, notes.PendingAttachment{ID: id, Filename: name, Staged: staged})
			source.WriteString("![Image](attachment://" + id + ")\n")
		}
		if len(input.files) > 0 {
			for index, path := range input.files {
				if preparation.Context.Err() != nil {
					break
				}
				prepared, prepareErr := imageio.PrepareFile(preparation.Context, path)
				admit(prepared, filepath.Base(path), prepareErr)
				if len(pending) >= media.MaxStagedItems && index+1 < len(input.files) {
					for _, remaining := range input.files[index+1:] {
						rejected = append(rejected,
							filepath.Base(remaining)+": eight staged images are already held; save first")
					}
					break
				}
			}
		} else if len(input.encoded) > 0 || input.bitmap != nil {
			var prepared media.Prepared
			var prepareErr error
			if input.bitmap != nil {
				encoded, encodeErr := imageio.EncodeBitmap(preparation.Context, input.bitmap)
				prepareErr = encodeErr
				if encodeErr == nil {
					// The bounded PNG encoder already validated the owned bitmap.
					prepared, prepareErr = media.Prepare(encoded, "png", input.bitmap.Width(), input.bitmap.Height())
				}
			} else {
				prepared, prepareErr = imageio.Prepare(preparation.Context, input.encoded)
			}
			admit(prepared, "Clipboard image", prepareErr)
		}
		inserted := source.String()
		mainthread.Start(func() {
			defer preparation.Finish()
			defer cancel()
			accepted := false
			defer func() {
				if !accepted {
					for _, item := range pending {
						item.Staged.Release()
					}
				}
			}()
			if a.stopped.Load() {
				return
			}
			a.mu.Lock()
			same := a.current == target.session
			a.imageCancel = nil
			a.mu.Unlock()
			a.state.ImageBusy = false
			if !same || preparation.Context.Err() != nil {
				a.publish()
				return
			}
			if len(rejected) > 0 {
				a.state.ImageError = fmt.Sprintf(
					"%d image inputs were not added. See notification details.", len(rejected))
				if a.publisher != nil {
					a.publisher.Create(notifications.Message{
						Source: "notes", Severity: notifications.Warning,
						Title: "Some images were not added", Message: a.state.ImageError,
						Details: strings.Join(rejected, "\n"),
					})
				}
			}
			if len(pending) == 0 {
				a.publish()
				return
			}
			if a.state.Busy {
				a.imageError(errors.New("finish the current note operation, then add the image again"))
				return
			}
			content := target.prefix + inserted + target.suffix
			if completeErr := preparation.Complete(content, pending); completeErr != nil {
				if errors.Is(completeErr, notes.ErrPreparationStale) {
					a.imageError(errors.New("the note changed; add the image again"))
				} else {
					a.imageError(fmt.Errorf("could not add images: %w", completeErr))
				}
				return
			}
			accepted = true
			a.imageOperation++
			a.imageRollbackSource = target.source
			a.imageSequence = target.session.Snapshot().Sequence
			a.state.ImageEdit = &imageEdit{
				Operation: a.imageOperation, Start: target.start, End: target.end, Text: inserted,
			}
			a.state.Source = content
			a.applySessionStatus(target.session.Snapshot())
			a.publish()
		})
	}()
}

func (a *Adapter) cancelImagePreparation() {
	a.mu.Lock()
	cancel := a.imageCancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *Adapter) rejectImageInsertion() {
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s == nil || s.Snapshot().Sequence != a.imageSequence {
		return
	}
	if err := s.Edit(a.imageRollbackSource); err != nil {
		a.setError(err)
		return
	}
	a.state.Source = a.imageRollbackSource
	a.state.ImageEdit = nil
	a.applySessionStatus(s.Snapshot())
	a.imageError(errors.New("the editor could not insert the image; finish typing and add it again"))
}

func (a *Adapter) resolveImage(ctx context.Context, owner, uri string) ([]byte, func(), error) {
	if a.store == nil || !strings.HasPrefix(uri, "attachment://") {
		return nil, nil, media.ErrNotFound
	}
	id := strings.TrimPrefix(uri, "attachment://")
	a.mu.Lock()
	var session *notes.Session
	for s := range a.sessions {
		if s.Snapshot().Note.ID == owner {
			session = s
			break
		}
	}
	a.mu.Unlock()
	if session != nil {
		return session.ReadMedia(ctx, id)
	}
	return a.store.ReadMedia(ctx, owner, id)
}

func (a *Adapter) stopImages() {
	a.cancelImagePreparation()
	markdownview.StopAttachmentResolver(a.engine)
}
