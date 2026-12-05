package datadb

import (
	"context"
	"database/sql"
	"fmt"
)

const notesSearchTable = `CREATE VIRTUAL TABLE notes_search USING fts5(
	id UNINDEXED, title, body, tokenize='unicode61 remove_diacritics 0'
)`

const notesSearchTextTable = `CREATE TABLE notes_search_text (
	id TEXT PRIMARY KEY NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
	title_norm TEXT NOT NULL,
	body_norm TEXT NOT NULL,
	snippet TEXT NOT NULL
) STRICT`

func createNotesSearch(ctx context.Context, tx *sql.Tx) error {
	for _, definition := range []string{notesSearchTable, notesSearchTextTable} {
		if _, err := tx.ExecContext(ctx, definition); err != nil {
			return fmt.Errorf("create Notes search index (FTS5 unicode61 is required): %w", err)
		}
	}
	return nil
}

func validateNotesSearch(ctx context.Context, tx *sql.Tx) error {
	if err := validateTable(ctx, tx, "notes_search", notesSearchTable); err != nil {
		return err
	}
	return validateTable(ctx, tx, "notes_search_text", notesSearchTextTable)
}
