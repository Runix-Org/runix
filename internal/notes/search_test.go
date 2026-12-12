package notes

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/usage"
)

type searchSuite struct {
	suite.Suite
	ctx      context.Context
	dataHome string
	data     *datadb.Store
	store    *Store
}

func TestSearchSuite(t *testing.T) { suite.Run(t, new(searchSuite)) }

func (s *searchSuite) SetupTest() {
	s.ctx = context.Background()
	var err error
	s.dataHome = filepath.Join(s.T().TempDir(), "data")
	s.data, err = datadb.Open(s.ctx, datadb.Environment{DataHome: s.dataHome})
	s.Require().NoError(err)
	s.store, err = Open(s.ctx, s.data, nil)
	s.Require().NoError(err)
}

func (s *searchSuite) TearDownTest() { s.Require().NoError(s.data.Close(s.ctx)) }

func (s *searchSuite) TestRankingAliasesTechnicalQueriesAndDeletedFiltering() {
	body, err := s.store.Save(s.ctx, Note{
		Title: "Zulu", Content: "# Zulu\n\nUse df -h, go.mod, and /etc/hosts; русский текст.",
	})
	s.Require().NoError(err)
	title, err := s.store.Save(s.ctx, Note{Title: "Alpha deployment", Content: "# Alpha deployment\n\nordinary text"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, insertErr := tx.ExecContext(s.ctx,
			`INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key) `+
				`VALUES('note',?,'network','network')`,
			body.ID)
		if insertErr != nil {
			return insertErr
		}
		_, insertErr = tx.ExecContext(s.ctx,
			`INSERT INTO favorite_preferences(provider_id,item_id,position) VALUES('note',?,0)`, title.ID)
		return insertErr
	}))
	got, err := s.store.Search(s.ctx, SearchRequest{Query: "network"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(body.ID, got[0].ID)
	got, err = s.store.Search(s.ctx, SearchRequest{Query: "df -h"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(body.ID, got[0].ID)
	got, err = s.store.Search(s.ctx, SearchRequest{Query: "go.mod"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(body.ID, got[0].ID)
	got, err = s.store.Search(s.ctx, SearchRequest{Query: "русский"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET deleted_ms=1,revision=revision+1 WHERE id=?`, body.ID)
		if updateErr != nil {
			return updateErr
		}
		return removeIndex(s.ctx, tx, body.ID)
	}))
	got, err = s.store.Search(s.ctx, SearchRequest{Query: "network"}, nil)
	s.Require().NoError(err)
	s.Empty(got)
}

func (s *searchSuite) TestWrongLayoutTitleFallbackPreservesBodyLiteralMatches() {
	wrongLayout, err := s.store.Save(s.ctx, Note{Title: "Привет", Content: "# Привет\n\nIndependent body"})
	s.Require().NoError(err)
	literalBody, err := s.store.Save(s.ctx, Note{
		Title: "Unrelated title", Content: "# Unrelated title\n\nThe literal query is ghbdtn.",
	})
	s.Require().NoError(err)

	got, err := s.store.Search(s.ctx, SearchRequest{Query: "ghbdtn"}, nil)
	s.Require().NoError(err)
	s.Len(got, 2)
	s.Equal(wrongLayout.ID, got[0].ID)
	s.Equal(5, got[0].Rank)
	s.Equal(literalBody.ID, got[1].ID)
	s.Equal(6, got[1].Rank)
}

func (s *searchSuite) TestLiteralTitleSuppressesWrongLayoutRepair() {
	wrongLayout, err := s.store.Save(s.ctx, Note{Title: "Привет", Content: "# Привет"})
	s.Require().NoError(err)
	literal, err := s.store.Save(s.ctx, Note{Title: "Ghbdtn", Content: "# Ghbdtn"})
	s.Require().NoError(err)

	got, err := s.store.Search(s.ctx, SearchRequest{Query: "ghbdtn"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(literal.ID, got[0].ID)
	s.NotEqual(wrongLayout.ID, got[0].ID)
}

func (s *searchSuite) TestLiteralAliasSuppressesWrongLayoutTitleRepair() {
	wrongLayout, err := s.store.Save(s.ctx, Note{Title: "Привет", Content: "# Привет"})
	s.Require().NoError(err)
	aliased, err := s.store.Save(s.ctx, Note{Title: "Unrelated", Content: "# Unrelated"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, insertErr := tx.ExecContext(s.ctx,
			`INSERT INTO alias_preferences(provider_id,item_id,alias_text,alias_key) `+
				`VALUES('note',?,'ghbdtn','ghbdtn')`, aliased.ID)
		return insertErr
	}))

	got, err := s.store.Search(s.ctx, SearchRequest{Query: "ghbdtn"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(aliased.ID, got[0].ID)
	s.NotEqual(wrongLayout.ID, got[0].ID)
}

func (s *searchSuite) TestTrashTitleSearchUsesWrongLayoutRepair() {
	note, err := s.store.Save(s.ctx, Note{Title: "Привет", Content: "# Привет"})
	s.Require().NoError(err)
	_, err = s.store.SoftDelete(s.ctx, note.ID, note.Revision)
	s.Require().NoError(err)

	got, err := s.store.ListTrash(s.ctx, "ghbdtn", 0, 10)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(note.ID, got[0].ID)
	s.Empty(got[0].Content)
}

func (s *searchSuite) TestSectionsPaginationCancellationAndRebuild() {
	var notes []Note
	for i := range 8 {
		n, err := s.store.Save(s.ctx, Note{
			Title:   "Note " + string(rune('A'+i)),
			Content: "# Note " + string(rune('A'+i)) + "\n\nshared searchable body",
		})
		s.Require().NoError(err)
		notes = append(notes, n)
	}
	stats := make(map[launchable.Identity]usage.Statistics)
	for i, n := range notes {
		stats[launchable.Identity{ProviderID: "note", ItemID: n.ID}] = usage.Statistics{
			LastSuccess: sql.NullInt64{Int64: int64(i + 1), Valid: true},
		}
	}
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(s.ctx,
			`INSERT INTO favorite_preferences(provider_id,item_id,position) VALUES('note',?,0)`, notes[0].ID)
		return err
	}))
	recent, err := s.store.Search(s.ctx, SearchRequest{Section: "Recent"}, stats)
	s.Require().NoError(err)
	s.Len(recent, 5)
	for _, result := range recent {
		s.NotEqual(notes[0].ID, result.ID)
	}
	allNotes, err := s.store.Search(s.ctx, SearchRequest{Section: "All Notes"}, stats)
	s.Require().NoError(err)
	s.Len(allNotes, 3)
	page, err := s.store.Search(s.ctx, SearchRequest{Query: "shared", Limit: 2, Offset: 2}, nil)
	s.Require().NoError(err)
	s.Len(page, 2)
	s.NotContains(page[0].Snippet, "\x00")
	ctx, cancel := context.WithCancel(s.ctx)
	cancel()
	_, err = s.store.Search(ctx, SearchRequest{Query: "shared"}, nil)
	s.ErrorIs(err, context.Canceled)
	s.Require().NoError(s.store.RebuildIndex(s.ctx))
	got, err := s.store.Search(s.ctx, SearchRequest{Query: "searchable"}, nil)
	s.Require().NoError(err)
	s.Len(got, 8)
}

func (s *searchSuite) TestSourceAndIndexRollbackTogether() {
	note, err := s.store.Save(s.ctx, Note{Title: "Original", Content: "# Original\n\nrollbackneedle"})
	s.Require().NoError(err)
	err = s.data.Write(s.ctx, func(tx *sql.Tx) error {
		updated := note
		updated.Content = "# Changed\n\nreplacementneedle"
		updated.Title = "Changed"
		if _, updateErr := tx.ExecContext(s.ctx, `UPDATE notes SET content=?,title=? WHERE id=?`,
			updated.Content, updated.Title, updated.ID); updateErr != nil {
			return updateErr
		}
		if indexErr := replaceIndex(s.ctx, tx, updated); indexErr != nil {
			return indexErr
		}
		return context.Canceled
	})
	s.ErrorIs(err, context.Canceled)
	old, err := s.store.Search(s.ctx, SearchRequest{Query: "rollbackneedle"}, nil)
	s.Require().NoError(err)
	s.Len(old, 1)
	newMatches, err := s.store.Search(s.ctx, SearchRequest{Query: "replacementneedle"}, nil)
	s.Require().NoError(err)
	s.Empty(newMatches)
}

func (s *searchSuite) TestTechnicalPunctuationDoesNotCollapseToUnrelatedTokens() {
	_, err := s.store.Save(s.ctx, Note{
		Title: "df sample", Content: "# df sample\n\nThe df command is unrelated to -h.",
	})
	s.Require().NoError(err)
	got, err := s.store.Search(s.ctx, SearchRequest{Query: "df -h"}, nil)
	s.Require().NoError(err)
	s.Empty(got)
}

func (s *searchSuite) TestSearchMeasurement300NoteCorpus() {
	ctx := s.ctx
	corpus := syntheticCorpus(300)
	started := time.Now()
	err := s.data.Write(ctx, func(tx *sql.Tx) error {
		for _, note := range corpus {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO notes(id,content,title,created_ms,updated_ms,revision) VALUES(?,?,?,?,?,?)`,
				note.ID, note.Content, note.Title, note.CreatedMS, note.UpdatedMS, note.Revision); err != nil {
				return err
			}
			if err := replaceIndex(ctx, tx, note); err != nil {
				return err
			}
		}
		return nil
	})
	s.Require().NoError(err)
	corpusElapsed := time.Since(started)
	s.Require().NoError(s.data.Close(ctx))
	s.data, err = datadb.Open(ctx, datadb.Environment{DataHome: s.dataHome})
	s.Require().NoError(err)
	s.store, err = Open(ctx, s.data, nil)
	s.Require().NoError(err)
	coldStart := time.Now()
	got, err := s.store.Search(ctx, SearchRequest{Query: "technical corpus", Limit: 20}, nil)
	s.Require().NoError(err)
	s.NotEmpty(got)
	cold := time.Since(coldStart)
	var timings []time.Duration
	for i := range 30 {
		query := "technical corpus"
		if i%3 == 0 {
			query = "go.mod"
		}
		if i%3 == 1 {
			query = "русский"
		}
		begin := time.Now()
		got, searchErr := s.store.Search(ctx, SearchRequest{Query: query, Limit: 20}, nil)
		s.Require().NoError(searchErr)
		s.NotEmpty(got)
		timings = append(timings, time.Since(begin))
	}
	sortDurations(timings)
	s.T().Logf("Notes search: notes=%d bytes=%d setup=%s reopened-cold=%s warm-p50=%s warm-p95=%s; "+
		"FTS5 unicode61; 256 Unicode characters, 100 results/page; 30 warm mixed queries",
		len(corpus), corpusBytes(corpus), corpusElapsed, cold, timings[len(timings)/2], timings[len(timings)-2])
}

func sortDurations(values []time.Duration) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func corpusBytes(notes []Note) int {
	total := 0
	for _, note := range notes {
		total += len(note.Content)
	}
	return total
}
