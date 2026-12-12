package notes

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"runix/internal/markdown"
)

func replaceIndex(ctx context.Context, tx *sql.Tx, note Note) error {
	if note.DeletedMS.Valid {
		return removeIndex(ctx, tx, note.ID)
	}
	return replaceIndexAnalyzed(ctx, tx, note, markdown.Analyze(note.Content))
}

func replaceIndexAnalyzed(ctx context.Context, tx *sql.Tx, note Note, doc markdown.Document) error {
	if doc.Error != nil {
		return fmt.Errorf("analyze note for search: %w", doc.Error)
	}
	if err := removeIndex(ctx, tx, note.ID); err != nil {
		return err
	}
	if note.DeletedMS.Valid {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO notes_search(id,title,body) VALUES(?,?,?)`,
		note.ID, note.Title, doc.PlainText); err != nil {
		return fmt.Errorf("index note: %w", err)
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO notes_search_text(id,title_norm,body_norm,snippet) VALUES(?,?,?,?)`,
		note.ID, searchNormalize(note.Title), searchNormalize(doc.PlainText), safeSnippet(doc.PlainText))
	return err
}

func removeIndex(ctx context.Context, tx *sql.Tx, id string) error {
	for _, statement := range []string{
		`DELETE FROM notes_search WHERE id=?`,
		`DELETE FROM notes_search_text WHERE id=?`,
	} {
		if _, err := tx.ExecContext(ctx, statement, id); err != nil {
			return fmt.Errorf("remove note search row: %w", err)
		}
	}
	return nil
}

func searchNormalize(value string) string {
	return strings.Join(strings.Fields(norm.NFC.String(cases.Fold().String(norm.NFC.String(value)))), " ")
}

// RebuildIndex reconstructs derived titles and indexes atomically from authoritative source.
func (s *Store) RebuildIndex(ctx context.Context) error {
	return s.data.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM notes_search; DELETE FROM notes_search_text`); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx,
			`SELECT id,content,title,created_ms,updated_ms,deleted_ms,revision FROM notes ORDER BY id`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var n Note
			if err := rows.Scan(&n.ID, &n.Content, &n.Title, &n.CreatedMS, &n.UpdatedMS,
				&n.DeletedMS, &n.Revision); err != nil {
				return err
			}
			doc := markdown.Analyze(n.Content)
			if doc.Error != nil {
				return doc.Error
			}
			if strings.TrimSpace(n.Title) == "" {
				n.Title = "Untitled Note"
				if _, err := tx.ExecContext(ctx, `UPDATE notes SET title=? WHERE id=?`, n.Title, n.ID); err != nil {
					return err
				}
			}
			if err := replaceIndexAnalyzed(ctx, tx, n, doc); err != nil {
				return err
			}
		}
		return rows.Err()
	})
}
