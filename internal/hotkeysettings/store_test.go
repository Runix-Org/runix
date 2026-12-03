package hotkeysettings

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/waylandhotkey"
)

type storeSuite struct{ suite.Suite }

func TestStoreSuite(t *testing.T) { suite.Run(t, new(storeSuite)) }

func (s *storeSuite) TestV3MigrationPreservesTargetsAndIntent() {
	path := filepath.Join(s.T().TempDir(), "hotkeys.json")
	legacy := `{"version":3,"assignments":[{"action":"toggle","keysym":112,"modifiers":8},` +
		`{"action":"command","provider_id":"runix","item_id":"settings","keysym":113,"modifiers":8},` +
		`{"action":"command","provider_id":"runix","item_id":"create-shortcut","keysym":114,"modifiers":8},` +
		`{"action":"command","provider_id":"runix","item_id":"notifications-history","keysym":115,"modifiers":8},` +
		`{"action":"command","provider_id":"runix","item_id":"translate","keysym":116,"modifiers":8}]}`
	s.Require().NoError(os.WriteFile(path, []byte(legacy), 0o600))
	migrationStore := store{path: path, writeExpected: durableWriteExpected}
	assignments, token, err := migrationStore.readAll()
	s.Require().NoError(err)
	s.Len(assignments, 5)
	s.NotEqual("absent", token)
	wantKeys := []uint32{'p', 'q', 'r', 's', 't'}
	for index, assignment := range assignments {
		s.Equal(assignment.BindingID(), assignment.ID)
		s.True(assignment.Enabled)
		s.Equal("press", assignment.Activation)
		s.NotNil(assignment.Preferred)
		s.Equal(waylandhotkey.TriggerKeyboard, assignment.Preferred.Kind)
		s.Equal(wantKeys[index], assignment.Preferred.Keyboard.Keysym)
		s.Equal(waylandhotkey.Super, assignment.Preferred.Keyboard.Modifiers)
	}
	originalID := assignments[0].ID
	changed := assignments[0]
	changedTrigger := *changed.Preferred
	changedTrigger.Keyboard.Keysym = 'z'
	changed.Preferred = &changedTrigger
	s.NotEqual(assignments[0].Label(), changed.Label())
	s.Equal(originalID, changed.BindingID())
	changedCommand := Assignment{Action: "command", ProviderID: "runix", ItemID: "settings", Preferred: &changedTrigger}
	s.Equal(assignments[1].ID, changedCommand.BindingID())
	s.Equal(originalID, (Assignment{Action: "toggle"}).BindingID(),
		"removal and re-addition preserve structural identity")
	before := assignments
	reloaded, secondToken, err := migrationStore.readAll()
	s.Require().NoError(err)
	s.Equal(before, reloaded)
	s.Equal(token, secondToken)
	data, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Contains(string(data), `"version": 4`)
}

func (s *storeSuite) TestInvalidV3IsPreservedByteForByte() {
	for _, raw := range []string{
		`{"version":3,"assignments":[{"action":"toggle","keysym":112,"modifiers":8,"unknown":true}]}`,
		`{"version":3,"assignments":[{"action":"command","provider_id":"bad","item_id":"translate",` +
			`"keysym":112,"modifiers":8}]}`,
		`{"version":3,"assignments":[{"action":"toggle","keysym":65307,"modifiers":8}]}`,
		`{"version":1,"assignments":[]}`,
		`{"version":2,"assignments":[]}`,
		`{"version":5,"assignments":[]}`,
		`{"version":3,"assignments":[]} trailing`,
	} {
		s.Run(raw, func() {
			path := filepath.Join(s.T().TempDir(), "hotkeys.json")
			s.Require().NoError(os.WriteFile(path, []byte(raw), 0o600))
			assignments, _, err := (store{path: path}).readAll()
			s.Error(err)
			s.Empty(assignments)
			got, readErr := os.ReadFile(path)
			s.Require().NoError(readErr)
			s.Equal(raw, string(got))
		})
	}
}

func (s *storeSuite) TestPostCommitSyncErrorReturnsMigratedIntentAndNewToken() {
	path := filepath.Join(s.T().TempDir(), "hotkeys.json")
	legacy := `{"version":3,"assignments":[{"action":"toggle","keysym":112,"modifiers":8}]}`
	s.Require().NoError(os.WriteFile(path, []byte(legacy), 0o600))
	migrationStore := store{path: path, write: func(path string, data []byte) (bool, error) {
		committed, err := durableWrite(path, data)
		if err != nil {
			return committed, err
		}
		return true, errors.New("directory sync failed")
	}}
	assignments, token, err := migrationStore.readAll()
	s.Error(err)
	var migrationFailure *migrationError
	s.Require().ErrorAs(err, &migrationFailure)
	s.True(migrationFailure.committed)
	s.Len(assignments, 1)
	s.NotEmpty(token)
	reloaded, reloadedToken, readErr := (store{path: path}).readAll()
	s.NoError(readErr)
	s.Equal(assignments, reloaded)
	s.Equal(token, reloadedToken)
}

func (s *storeSuite) TestPreCommitMigrationFailureLeavesV3Untouched() {
	path := filepath.Join(s.T().TempDir(), "hotkeys.json")
	legacy := `{"version":3,"assignments":[{"action":"toggle","keysym":112,"modifiers":8}]}`
	s.Require().NoError(os.WriteFile(path, []byte(legacy), 0o600))
	migrationStore := store{path: path, write: func(string, []byte) (bool, error) {
		return false, errors.New("rename failed")
	}}
	assignments, _, err := migrationStore.readAll()
	s.Error(err)
	var migrationFailure *migrationError
	s.Require().ErrorAs(err, &migrationFailure)
	s.False(migrationFailure.committed)
	s.Len(assignments, 1)
	got, readErr := os.ReadFile(path)
	s.Require().NoError(readErr)
	s.Equal(legacy, string(got))
}

func (s *storeSuite) TestExternalChangeBeforeMigrationWriteIsPreserved() {
	path := filepath.Join(s.T().TempDir(), "hotkeys.json")
	original := `{"version":3,"assignments":[{"action":"toggle","keysym":112,"modifiers":8}]}`
	external := `{"version":3,"assignments":[{"action":"toggle","keysym":113,"modifiers":8}]}`
	s.Require().NoError(os.WriteFile(path, []byte(original), 0o600))
	migrationStore := store{path: path, write: func(string, []byte) (bool, error) {
		if err := os.WriteFile(path, []byte(external), 0o600); err != nil {
			return false, err
		}
		return false, nil
	}}
	assignments, _, err := migrationStore.readAll()
	s.Error(err)
	s.Empty(assignments)
	got, readErr := os.ReadFile(path)
	s.Require().NoError(readErr)
	s.Equal(external, string(got))
}

func (s *storeSuite) TestV4RequiredFieldsRejectNull() {
	cases := []struct{ valid, null string }{
		{`"enabled":true`, `"enabled":null`},
		{`"activation":"press"`, `"activation":null`},
		{`"id":"runix:toggle"`, `"id":null`},
		{`"action":"toggle"`, `"action":null`},
	}
	for _, tc := range cases {
		path := filepath.Join(s.T().TempDir(), "hotkeys.json")
		raw := `{"version":4,"assignments":[{"id":"runix:toggle","action":"toggle",` +
			`"enabled":true,"activation":"press"}]}`
		raw = strings.Replace(raw, tc.valid, tc.null, 1)
		s.Require().NoError(os.WriteFile(path, []byte(raw), 0o600))
		_, _, err := (store{path: path}).readAll()
		s.Error(err)
	}
}

func (s *storeSuite) TestDurableWriteRejectsStaleDigest() {
	path := filepath.Join(s.T().TempDir(), "hotkeys.json")
	original := []byte(`{"version":3,"assignments":[]}`)
	s.Require().NoError(os.WriteFile(path, original, 0o600))
	expected := sha256.Sum256([]byte("different file contents"))
	committed, err := durableWriteExpected(path, []byte(`{"version":4,"assignments":[]}`), &expected)
	s.False(committed)
	s.Error(err)
	got, readErr := os.ReadFile(path)
	s.Require().NoError(readErr)
	s.Equal(original, got)
}
