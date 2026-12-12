package notes

import (
	"database/sql"
	"strings"
	"time"

	"runix/internal/launchable"
	"runix/internal/usage"
)

func (s *searchSuite) TestLiteralFragmentsLateBodyAndPlainSpecialInput() {
	note, err := s.store.Save(s.ctx, Note{
		Title: "Reference",
		Content: "# Reference\n\n" + strings.Repeat("padding ", 200) +
			"Привет Straße café df -h go.mod /etc/hosts 100% a_b * \"literal\" __notes_fts_probe__",
	})
	s.Require().NoError(err)
	for _, query := range []string{
		"ивет", "STRASSE", "cafe\u0301", "df -h", "go.mod", "/etc/hosts", "100%", "a_b", "*", "\"literal\"",
	} {
		s.Run(query, func() {
			got, searchErr := s.store.Search(s.ctx, SearchRequest{Query: query}, nil)
			s.Require().NoError(searchErr)
			s.Require().Len(got, 1)
			s.Equal(note.ID, got[0].ID)
		})
	}
	for _, query := range []string{"df -x", "go/mod", "cafe", "\" OR title:*", "NOT nonexistent"} {
		got, searchErr := s.store.Search(s.ctx, SearchRequest{Query: query}, nil)
		s.Require().NoError(searchErr)
		s.Empty(got, query)
	}
	// Index schema validation must not reject an ordinary note containing the former probe text.
	_, err = Open(s.ctx, s.data, nil)
	s.Require().NoError(err)
}

func (s *searchSuite) TestRelevanceBeforeFavoritesAndBody() {
	body, err := s.store.Save(s.ctx, Note{Title: "Other", Content: "# Other\n\nAlpha editor"})
	s.Require().NoError(err)
	fuzzy, err := s.store.Save(s.ctx, Note{Title: "Alphabet editor", Content: "# Alphabet editor"})
	s.Require().NoError(err)
	exact, err := s.store.Save(s.ctx, Note{Title: "Alpha", Content: "# Alpha"})
	s.Require().NoError(err)
	alias, err := s.store.Save(s.ctx, Note{Title: "Different", Content: "# Different"})
	s.Require().NoError(err)
	s.Require().NoError(s.data.Write(s.ctx, func(tx *sql.Tx) error {
		if _, writeErr := tx.ExecContext(s.ctx,
			`INSERT INTO favorite_preferences VALUES('note',?,0)`, body.ID); writeErr != nil {
			return writeErr
		}
		_, writeErr := tx.ExecContext(s.ctx, `INSERT INTO alias_preferences VALUES('note',?,'alpha','alpha')`, alias.ID)
		return writeErr
	}))
	got, err := s.store.Search(s.ctx, SearchRequest{Query: "alpha"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 4)
	s.Equal([]string{alias.ID, exact.ID, fuzzy.ID, body.ID}, []string{got[0].ID, got[1].ID, got[2].ID, got[3].ID})
	got, err = s.store.Search(s.ctx, SearchRequest{Query: "alphbt"}, nil)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(fuzzy.ID, got[0].ID)
}

func (s *searchSuite) TestSaveImmediatelyAppearsFirstInRecentWithoutUsageHistory() {
	older, err := s.store.Save(s.ctx, Note{Title: "Older", Content: "older"})
	s.Require().NoError(err)
	newer, err := s.store.Save(s.ctx, Note{Title: "Newer", Content: "newer"})
	s.Require().NoError(err)
	s.Greater(newer.UpdatedMS, older.UpdatedMS)

	recent, err := s.store.Search(s.ctx, SearchRequest{Section: "Recent"}, nil)
	s.Require().NoError(err)
	s.Require().NotEmpty(recent)
	s.Equal(newer.ID, recent[0].ID)
	all, err := s.store.Search(s.ctx, SearchRequest{Section: "All Notes"}, nil)
	s.Require().NoError(err)
	for _, result := range all {
		s.NotEqual(newer.ID, result.ID)
	}

	unchanged, err := s.store.Save(s.ctx, newer)
	s.Require().NoError(err)
	s.Equal(newer.UpdatedMS, unchanged.UpdatedMS)
	recent, err = s.store.Search(s.ctx, SearchRequest{Section: "Recent"}, nil)
	s.Require().NoError(err)
	s.Equal(newer.ID, recent[0].ID)
	s.NotEqual(older.ID, newer.ID)

	opened := map[launchable.Identity]usage.Statistics{
		{ProviderID: "note", ItemID: older.ID}: {LastSuccess: sql.NullInt64{
			Int64: newer.UpdatedMS + 1, Valid: true,
		}},
	}
	recent, err = s.store.Search(s.ctx, SearchRequest{Section: "Recent"}, opened)
	s.Require().NoError(err)
	s.Equal(older.ID, recent[0].ID)
	s.Require().Eventually(func() bool { return nowMS() > newer.UpdatedMS+1 }, time.Second, time.Millisecond)
	newer.Title = "Renamed"
	renamed, err := s.store.Save(s.ctx, newer)
	s.Require().NoError(err)
	s.Equal(newer.ID, renamed.ID)
	recent, err = s.store.Search(s.ctx, SearchRequest{Section: "Recent"}, opened)
	s.Require().NoError(err)
	s.Require().Len(recent, 2)
	s.Equal("Renamed", recent[0].Title)
	_, err = s.store.SoftDelete(s.ctx, renamed.ID, renamed.Revision)
	s.Require().NoError(err)
	recent, err = s.store.Search(s.ctx, SearchRequest{Section: "Recent"}, opened)
	s.Require().NoError(err)
	s.Require().Len(recent, 1)
	s.Equal(older.ID, recent[0].ID)
}

func (s *searchSuite) TestRecentIncludesEpochAndHomeSectionsStayDisjoint() {
	first, err := s.store.Save(s.ctx, Note{Title: "First", Content: "first"})
	s.Require().NoError(err)
	second, err := s.store.Save(s.ctx, Note{Title: "Second", Content: "second"})
	s.Require().NoError(err)
	stats := map[launchable.Identity]usage.Statistics{
		{ProviderID: "note", ItemID: first.ID}: {LastSuccess: sql.NullInt64{
			Int64: second.UpdatedMS + 2, Valid: true,
		}},
		{ProviderID: "note", ItemID: second.ID}: {LastSuccess: sql.NullInt64{
			Int64: second.UpdatedMS + 1, Valid: true,
		}},
	}
	got, err := s.store.Search(s.ctx, SearchRequest{Section: "Recent"}, stats)
	s.Require().NoError(err)
	s.Require().Len(got, 2)
	s.Equal(first.ID, got[0].ID)
	s.Equal(second.ID, got[1].ID)
	got, err = s.store.Search(s.ctx, SearchRequest{Section: "All Notes"}, stats)
	s.Require().NoError(err)
	s.Empty(got)
	_, err = s.store.Search(s.ctx, SearchRequest{Query: strings.Repeat("я", 257)}, nil)
	s.Error(err)
	_, err = s.store.Search(s.ctx, SearchRequest{Query: string([]byte{0xff})}, nil)
	s.Error(err)
}
