package product

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/confirmation"
	"runix/internal/launchable"
	"runix/internal/usage"
)

type aliasAdapterSuite struct{ suite.Suite }

func TestAliasAdapterSuite(t *testing.T) { suite.Run(t, new(aliasAdapterSuite)) }

func (s *aliasAdapterSuite) TestAliasDirtyTracksNormalizedDisplayText() {
	s.False(aliasDirty("", ""))
	s.False(aliasDirty("café", "Cafe\u0301"), "canonically equivalent text is unchanged")
	s.False(aliasDirty("some alias", "  SOME ALIAS  "), "normalization to the same display text is unchanged")
	s.True(aliasDirty("straße", "STRASSE"), "folded keys do not erase display-text changes")
	s.True(aliasDirty("valid", ""))
	s.True(aliasDirty("valid", "bad\u0000text"), "invalid edits remain dirty")
}

func (s *aliasAdapterSuite) TestTerminalOperationStillBlocksRawEditorCommands() {
	history := testPreferenceSession(s.T(), usage.Environment{StateHome: s.T().TempDir()})
	s.T().Cleanup(history.Close)
	s.Require().Eventually(func() bool { return history.Aliases().Known() }, 2*time.Second, time.Millisecond)
	adapter := &aliasAdapter{history: history, editor: aliasEditor{
		active: true, instance: 1, revision: 2, operation: 9, text: "draft",
	}}
	for _, action := range []string{"edit", "cancel", "submit"} {
		s.False(adapter.command(aliasCommand{Action: action, Instance: 1, Revision: 2, Text: "changed"}), action)
	}
	s.Equal("draft", adapter.editor.text)
}

func (s *aliasAdapterSuite) TestStaleAliasDecisionCannotCloseReplacement() {
	adapter := &aliasAdapter{
		exitID: 2,
		editor: aliasEditor{active: true, instance: 8, revision: 3, text: "replacement"},
	}
	adapter.resolveExit(1, 7, 4, confirmation.Confirmed)
	s.True(adapter.editor.active)
	s.Equal(uint64(8), adapter.editor.instance)
	adapter.resolveExit(2, 7, 4, confirmation.Confirmed)
	s.True(adapter.editor.active, "a result for a different instance cannot close this editor")
	s.Equal("replacement", adapter.editor.text)
}

func (s *aliasAdapterSuite) TestTerminalWriteFailureKeepsDraftAndCommittedAlias() {
	root := s.T().TempDir()
	history := testPreferenceSession(s.T(), usage.Environment{StateHome: root})
	s.T().Cleanup(history.Close)
	s.Require().Eventually(func() bool { return history.Aliases().Known() }, 2*time.Second, time.Millisecond)
	owner := launchable.Identity{ProviderID: "desktop", ItemID: "fixture.desktop"}
	firstID, err := history.SetAlias(owner, "old alias")
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := history.Aliases().Operation()
		return op.ID == firstID && !op.Pending
	}, 2*time.Second, time.Millisecond)
	s.Require().NoError(history.Aliases().Operation().Err)

	db, err := sql.Open("sqlite", filepath.Join(root, "data", "runix", "db.sqlite"))
	s.Require().NoError(err)
	defer db.Close()
	_, err = db.ExecContext(s.T().Context(), `CREATE TRIGGER alias_write_failure BEFORE UPDATE ON alias_preferences
BEGIN SELECT RAISE(FAIL, 'Private alias save failure'); END;`)
	s.Require().NoError(err)

	previous := history.Aliases()
	operation, err := history.SetAlias(owner, "new alias")
	s.Require().NoError(err)
	adapter := &aliasAdapter{
		history: history, previous: previous,
		editor: aliasEditor{
			active: true, editing: true, instance: 9, identity: owner,
			text: "new alias", operation: operation,
		},
	}
	s.Require().Eventually(func() bool {
		op := history.Aliases().Operation()
		return op.ID == operation && !op.Pending
	}, 2*time.Second, time.Millisecond)

	s.False(adapter.refresh())
	s.True(adapter.editor.active, "terminal write failure must keep the editor open")
	s.Equal("new alias", adapter.editor.text, "terminal write failure must retain the draft")
	s.Contains(adapter.editor.errText, "Could not save this alias")
	s.Zero(adapter.editor.operation, "terminal failure must be handled once")
	revision := adapter.editor.revision
	errorText := adapter.editor.errText
	s.False(adapter.refresh(), "an unrelated refresh must not process the same failure again")
	s.Equal(revision, adapter.editor.revision)
	s.Equal(errorText, adapter.editor.errText)
	committed, ok := history.Aliases().Get(owner)
	s.True(ok)
	s.Equal("old alias", committed.Text, "failed update must preserve the committed alias")
	_, err = db.ExecContext(s.T().Context(), `DROP TRIGGER alias_write_failure`)
	s.Require().NoError(err)
	retryID, err := history.SetAlias(owner, "new alias")
	s.Require().NoError(err)
	s.Require().Eventually(func() bool {
		op := history.Aliases().Operation()
		return op.ID == retryID && !op.Pending
	}, 2*time.Second, time.Millisecond)
	s.Require().NoError(history.Aliases().Operation().Err)
	retried, ok := history.Aliases().Get(owner)
	s.True(ok)
	s.Equal("new alias", retried.Text, "a failed durable write can be retried successfully")
}
