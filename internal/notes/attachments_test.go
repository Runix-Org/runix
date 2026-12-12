package notes

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"runix/internal/markdown"
	"runix/internal/media"
)

// Payloads are intentionally tiny backend fixtures, not codec-validation evidence.
func (s *lifecycleSuite) stageImage() *media.Staged {
	prepared, err := media.Prepare([]byte("immutable image fixture"), "png", 2, 3)
	s.Require().NoError(err)
	staged, err := s.store.media.Stage(s.ctx, prepared)
	s.Require().NoError(err)
	s.T().Cleanup(staged.Release)
	return staged
}

func (s *lifecycleSuite) newAttachment() string {
	id, err := NewID()
	s.Require().NoError(err)
	return id
}

func (s *lifecycleSuite) mediaCounts() (objects, blobs, links int) {
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		for _, query := range []struct {
			text string
			into *int
		}{
			{`SELECT count(*) FROM media_objects`, &objects},
			{`SELECT count(*) FROM media_blobs`, &blobs},
			{`SELECT count(*) FROM note_attachments`, &links},
		} {
			if err := tx.QueryRowContext(s.ctx, query.text).Scan(query.into); err != nil {
				return err
			}
		}
		return nil
	}))
	return objects, blobs, links
}

func (s *lifecycleSuite) detached(id string) bool {
	var detached sql.NullInt64
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(s.ctx, `SELECT detached_ms FROM note_attachments WHERE id=?`, id).Scan(&detached)
	}))
	return detached.Valid
}

func (s *lifecycleSuite) TestDuplicateMediaRewritesOnlyRealOwnedImageURIs() {
	own, foreign := s.newAttachment(), s.newAttachment()
	staged := s.stageImage()
	foreignNote, err := s.store.SaveWithAttachments(s.ctx,
		Note{Title: "Foreign", Content: "![foreign](attachment://" + foreign + ")"},
		[]PendingAttachment{{ID: foreign, Staged: staged}})
	s.Require().NoError(err)
	uri := "attachment://" + own
	content := "# Exact bytes\r\n\r\n![inline](" + uri + " \"title\")\n" +
		"![again][asset]\n\n[asset]: <" + uri + "> 'reference title'\n" +
		"`![code](" + uri + ")`\n\n```md\n![fenced](" + uri + ")\n```\n" +
		"\\![escaped](" + uri + ")\n[ordinary](" + uri + ")\n" +
		"![foreign](attachment://" + foreign + ")\n![invalid](attachment://bad)\n"
	source, err := s.store.SaveWithAttachments(s.ctx, Note{Title: "Exact bytes", Content: content},
		[]PendingAttachment{{ID: own, Filename: "original.png", Staged: staged}})
	s.Require().NoError(err)
	copy, err := s.store.Duplicate(s.ctx, source.ID, source.Revision)
	s.Require().NoError(err)
	var newID, mediaID, sourceMedia, filename string
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		if readErr := tx.QueryRowContext(s.ctx,
			`SELECT id,media_id,filename FROM note_attachments WHERE note_id=?`, copy.ID).
			Scan(&newID, &mediaID, &filename); readErr != nil {
			return readErr
		}
		return tx.QueryRowContext(s.ctx, `SELECT media_id FROM note_attachments WHERE id=?`, own).Scan(&sourceMedia)
	}))
	s.NotEqual(own, newID)
	s.Equal(sourceMedia, mediaID)
	s.Equal("original.png", filename)
	expected := "# Exact bytes\r\n\r\n![inline](attachment://" + newID + " \"title\")\n" +
		"![again][asset]\n\n[asset]: <attachment://" + newID + "> 'reference title'\n" +
		"`![code](" + uri + ")`\n\n```md\n![fenced](" + uri + ")\n```\n" +
		"\\![escaped](" + uri + ")\n[ordinary](" + uri + ")\n" +
		"![foreign](attachment://" + foreign + ")\n![invalid](attachment://bad)\n"
	s.Equal(expected, copy.Content)
	s.Equal(source.Title, copy.Title)
	unchanged, err := s.store.Get(s.ctx, source.ID)
	s.Require().NoError(err)
	s.Equal(content, unchanged.Content)
	foreignUnchanged, err := s.store.Get(s.ctx, foreignNote.ID)
	s.Require().NoError(err)
	s.Equal(foreignNote.Content, foreignUnchanged.Content)
	objects, blobs, links := s.mediaCounts()
	s.Equal(1, objects)
	s.Equal(1, blobs)
	s.Equal(3, links)
}

func (s *lifecycleSuite) TestSaveDetachesOnlyOwnASTReferencesAndReactivatesUndo() {
	id := s.newAttachment()
	uri := "attachment://" + id
	note, err := s.store.SaveWithAttachments(s.ctx,
		Note{Title: "Image", Content: "![image](" + uri + ")\n![repeat](" + uri + ")"},
		[]PendingAttachment{{ID: id, Staged: s.stageImage()}})
	s.Require().NoError(err)
	s.False(s.detached(id))
	original := note.Content
	note.Content = "`![code](" + uri + ")`\n\\![escaped](" + uri + ")\n[link](" + uri + ")"
	note, err = s.store.Save(s.ctx, note)
	s.Require().NoError(err)
	s.True(s.detached(id))
	foreign, err := s.store.Save(s.ctx, Note{Title: "Foreign image", Content: original})
	s.Require().NoError(err)
	s.True(s.detached(id), "typing a foreign ID must not reactivate its relation")
	copy, err := s.store.Duplicate(s.ctx, foreign.ID, foreign.Revision)
	s.Require().NoError(err)
	s.Equal(original, copy.Content, "foreign unresolved URIs stay editable but acquire no ownership")
	note.Content = original
	note, err = s.store.Save(s.ctx, note)
	s.Require().NoError(err)
	s.False(s.detached(id))
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	s.False(s.detached(id), "trash retains its image references")
	restored, err := s.store.Restore(s.ctx, note.ID, deleted.Revision)
	s.Require().NoError(err)
	s.Equal(original, restored.Content)
	s.False(s.detached(id))
}

func (s *lifecycleSuite) TestFailedMediaSaveRollsBackSourceIndexBlobsAndRelations() {
	note, err := s.store.Save(s.ctx, Note{Title: "Before", Content: "before"})
	s.Require().NoError(err)
	id := s.newAttachment()
	staged := s.stageImage()
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, triggerErr := tx.ExecContext(s.ctx, `CREATE TRIGGER reject_media_index BEFORE INSERT ON notes_search_text
			BEGIN SELECT RAISE(ABORT, 'fixture index failure'); END`)
		return triggerErr
	}))
	pending := []PendingAttachment{{ID: id, Staged: staged}}
	next := note
	next.Content = "after ![image](attachment://" + id + ")"
	_, err = s.store.SaveWithAttachments(s.ctx, next, pending)
	s.Error(err)
	loaded, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(note, loaded)
	objects, blobs, links := s.mediaCounts()
	s.Zero(objects)
	s.Zero(blobs)
	s.Zero(links)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, dropErr := tx.ExecContext(s.ctx, `DROP TRIGGER reject_media_index`)
		return dropErr
	}))
	saved, err := s.store.SaveWithAttachments(s.ctx, next, pending)
	s.Require().NoError(err, "failure must retain staging for retry")
	s.Equal(next.Content, saved.Content)
	objects, blobs, links = s.mediaCounts()
	s.Equal(1, objects)
	s.Equal(1, blobs)
	s.Equal(1, links)
}

func (s *lifecycleSuite) TestInvalidPendingAndForeignAttachmentCollisionAreAtomic() {
	id := s.newAttachment()
	staged := s.stageImage()
	source, err := s.store.SaveWithAttachments(s.ctx,
		Note{Title: "Image", Content: "![image](attachment://" + id + ")"},
		[]PendingAttachment{{ID: id, Staged: staged}})
	s.Require().NoError(err)
	for _, content := range []string{"no image", "`![code](attachment://" + id + ")`", source.Content} {
		_, saveErr := s.store.SaveWithAttachments(s.ctx, Note{Title: "Invalid pending", Content: content},
			[]PendingAttachment{{ID: id, Staged: staged}})
		s.Error(saveErr)
	}
	_, err = s.store.SaveWithAttachments(s.ctx, Note{Title: source.Title, Content: source.Content},
		[]PendingAttachment{{ID: id, Staged: staged}, {ID: id, Staged: staged}})
	s.Error(err)
	objects, blobs, links := s.mediaCounts()
	s.Equal(1, objects)
	s.Equal(1, blobs)
	s.Equal(1, links)
	loaded, err := s.store.Get(s.ctx, source.ID)
	s.Require().NoError(err)
	s.Equal(source, loaded)
}

func (s *lifecycleSuite) TestPurgeOneOfTwoNotesRetainsSharedMediaAndOtherOwnership() {
	id := s.newAttachment()
	note, err := s.store.SaveWithAttachments(s.ctx, Note{Title: "Image", Content: "![image](attachment://" + id + ")"},
		[]PendingAttachment{{ID: id, Staged: s.stageImage()}})
	s.Require().NoError(err)
	copy, err := s.store.Duplicate(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	deleted, err := s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)
	var cleanup *CleanupError
	s.ErrorAs(s.store.Purge(s.ctx, note.ID, deleted.Revision, nil), &cleanup)
	objects, blobs, links := s.mediaCounts()
	s.Equal(1, objects)
	s.Equal(1, blobs)
	s.Equal(1, links)
	loaded, err := s.store.Get(s.ctx, copy.ID)
	s.Require().NoError(err)
	s.Equal(copy.Content, loaded.Content)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		rows, queryErr := tx.QueryContext(s.ctx, `PRAGMA foreign_key_check`)
		if queryErr != nil {
			return queryErr
		}
		defer func() { s.NoError(rows.Close()) }()
		s.False(rows.Next())
		return rows.Err()
	}))
}

func (s *lifecycleSuite) TestPublishSeesCommittedMediaAndCancellationDoesNotUndoSuccess() {
	id := s.newAttachment()
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	var changes []Change
	s.store.changed = func(change Change) {
		changes = append(changes, change)
		objects, blobs, links := s.mediaCounts()
		s.Equal(1, objects)
		s.Equal(1, blobs)
		s.Equal(1, links)
		cancel()
	}
	note, err := s.store.SaveWithAttachments(ctx, Note{Title: "Image", Content: "![image](attachment://" + id + ")"},
		[]PendingAttachment{{ID: id, Staged: s.stageImage()}})
	s.Require().NoError(err)
	s.Require().Len(changes, 1)
	s.Equal(note.ID, changes[0].ID)
	s.ErrorIs(ctx.Err(), context.Canceled)
	loaded, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(note, loaded)
	_, err = s.store.SaveWithAttachments(ctx,
		Note{Title: "Cancelled", Content: "![image](attachment://" + s.newAttachment() + ")"}, nil)
	s.True(errors.Is(err, context.Canceled))
}

func (s *lifecycleSuite) TestAttachmentIDsUseSemanticReferencesAndNormalizeUUIDCase() {
	id := s.newAttachment()
	doc := markdown.Analyze("![one](attachment://" + id + ") ![two](attachment://" + strings.ToUpper(id) + ")")
	s.Require().NoError(doc.Error)
	s.Equal([]string{id}, imageAttachmentIDs(doc))
}

func (s *lifecycleSuite) TestDuplicateIndexFailureRollsBackClonedRelations() {
	id := s.newAttachment()
	note, err := s.store.SaveWithAttachments(s.ctx, Note{Title: "Image", Content: "![image](attachment://" + id + ")"},
		[]PendingAttachment{{ID: id, Staged: s.stageImage()}})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, triggerErr := tx.ExecContext(s.ctx, `CREATE TRIGGER reject_duplicate_index
			BEFORE INSERT ON notes_search_text BEGIN SELECT RAISE(ABORT, 'fixture index failure'); END`)
		return triggerErr
	}))
	var publications int
	s.store.changed = func(Change) { publications++ }
	_, err = s.store.Duplicate(s.ctx, note.ID, note.Revision)
	s.Error(err)
	s.Zero(publications)
	objects, blobs, links := s.mediaCounts()
	s.Equal(1, objects)
	s.Equal(1, blobs)
	s.Equal(1, links)
	loaded, err := s.store.Get(s.ctx, note.ID)
	s.Require().NoError(err)
	s.Equal(note, loaded)
	s.Require().NoError(s.data.Read(s.ctx, func(tx *sql.Tx) error {
		var count int
		if queryErr := tx.QueryRowContext(s.ctx, `SELECT count(*) FROM notes`).Scan(&count); queryErr != nil {
			return queryErr
		}
		s.Equal(1, count)
		return nil
	}))
}
