package hotkeysettings

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/waylandhotkey"
)

type storeSuite struct {
	suite.Suite
	values *preferences.Database
	store  store
}

func TestStoreSuite(t *testing.T) { suite.Run(t, new(storeSuite)) }

func testCatalogAssignment(provider, item string, combination waylandhotkey.Combination) Assignment {
	assignment := Assignment{
		Action: "command", ProviderID: provider, ItemID: item,
		Preferred: trigger(combination), Enabled: true, Activation: "press",
	}
	assignment.ID = assignment.BindingID()
	return assignment
}

func (s *storeSuite) SetupTest() {
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: s.T().TempDir()})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	s.values = preferences.NewDatabase(data)
	s.store = store{values: s.values}
}

type storeFaultValues struct {
	preferences.Values
	update func(func(map[string]json.RawMessage) error) error
	read   func() (map[string]json.RawMessage, error)
}

func (v storeFaultValues) Update(change func(map[string]json.RawMessage) error) error {
	return v.update(change)
}

func (v storeFaultValues) Read() (map[string]json.RawMessage, error) {
	if v.read != nil {
		return v.read()
	}
	return v.Values.Read()
}

func (s *storeSuite) TestSQLRoundTripPreservesIntentAndUsesBareArray() {
	toggle := Assignment{
		ID: "runix:toggle", Action: "toggle", Preferred: trigger(combo('p')),
		Enabled: true, Activation: "press",
	}
	command := testAssignment("notes-create", combo('n'))
	application := testCatalogAssignment("applications", "org.example.editor", combo('e'))
	shortcut := testCatalogAssignment("shortcuts", "https_example_org", combo('u'))
	note := testCatalogAssignment("notes", "note-123", combo('o'))
	command.Enabled = false
	want := []Assignment{toggle, command, application, shortcut, note}
	committed, err := s.store.saveAll(want, "absent")
	s.Require().NoError(err)
	s.True(committed)
	got, token, err := s.store.readAll()
	s.Require().NoError(err)
	s.Equal(want, got)
	values, err := s.values.Read()
	s.Require().NoError(err)
	var array []Assignment
	s.Require().NoError(json.Unmarshal(values[AssignmentsKey], &array))
	s.Equal(want, array)
	got[0].Preferred = trigger(combo('z'))
	s.Equal(toggle.ID, got[0].BindingID())
	committed, err = s.store.saveAll(got, token)
	s.Require().NoError(err)
	s.True(committed)
	reloaded, _, err := s.store.readAll()
	s.Require().NoError(err)
	s.Equal(got, reloaded)
}

func (s *storeSuite) TestStaleTransactionTokenPreservesExternalIntent() {
	want := []Assignment{testAssignment("settings", combo('p'))}
	external := []Assignment{testAssignment("translate", combo('t'))}
	s.store.values = storeFaultValues{
		Values: s.values,
		update: func(change func(map[string]json.RawMessage) error) error {
			committed, err := (store{values: s.values}).saveAll(external, "absent")
			s.Require().NoError(err)
			s.Require().True(committed)
			return s.values.Update(change)
		},
	}
	committed, err := s.store.saveAll(want, "absent")
	s.False(committed)
	s.Error(err)
	got, _, err := (store{values: s.values}).readAll()
	s.Require().NoError(err)
	s.Equal(external, got)
}

func (s *storeSuite) TestFailedTransactionPreservesSavedIntent() {
	want := []Assignment{testAssignment("settings", combo('p'))}
	committed, err := s.store.saveAll(want, "absent")
	s.Require().NoError(err)
	s.Require().True(committed)
	_, token, err := s.store.readAll()
	s.Require().NoError(err)
	s.store.values = storeFaultValues{
		Values: s.values,
		update: func(change func(map[string]json.RawMessage) error) error {
			return s.values.Update(func(values map[string]json.RawMessage) error {
				if changeErr := change(values); changeErr != nil {
					return changeErr
				}
				return errors.New("transaction cancelled")
			})
		},
	}
	committed, err = s.store.saveAll(nil, token)
	s.False(committed)
	s.Error(err)
	got, gotToken, err := s.store.readAll()
	s.Require().NoError(err)
	s.Equal(want, got)
	s.Equal(token, gotToken)
}

func (s *storeSuite) TestPostCommitErrorReconcilesDurableIntent() {
	want := []Assignment{testAssignment("settings", combo('p'))}
	s.store.values = storeFaultValues{
		Values: s.values,
		update: func(change func(map[string]json.RawMessage) error) error {
			if err := s.values.Update(change); err != nil {
				return err
			}
			return errors.New("commit acknowledgement lost")
		},
	}
	committed, err := s.store.saveAll(want, "absent")
	s.True(committed)
	s.Error(err)
	got, _, err := s.store.readAll()
	s.Require().NoError(err)
	s.Equal(want, got)
}

func (s *storeSuite) TestUnreadableCommitIsReportedAsUncertain() {
	s.store.values = storeFaultValues{
		Values: s.values,
		read:   func() (map[string]json.RawMessage, error) { return nil, errors.New("read unavailable") },
		update: func(change func(map[string]json.RawMessage) error) error {
			if err := s.values.Update(change); err != nil {
				return err
			}
			return errors.New("commit acknowledgement lost")
		},
	}
	committed, err := s.store.saveAll([]Assignment{testAssignment("settings", combo('p'))}, "absent")
	s.False(committed)
	var uncertain *uncertainSaveError
	s.ErrorAs(err, &uncertain)
}

func (s *storeSuite) TestInvalidSQLIntentCannotBeOverwrittenByOrdinarySave() {
	valid := `[{"id":"runix:toggle","action":"toggle","enabled":true,"activation":"press"}]`
	cases := []string{
		`null`, `{}`, `[{}]`,
		strings.Replace(valid, `"enabled":true`, `"enabled":null`, 1),
		strings.Replace(valid, `"activation":"press"`, `"activation":null`, 1),
		strings.Replace(valid, `"id":"runix:toggle"`, `"id":null`, 1),
		strings.Replace(valid, `"action":"toggle"`, `"action":null`, 1),
		strings.Replace(valid, `"activation":"press"`, `"activation":"press","unknown":true`, 1),
	}
	for _, raw := range cases {
		s.Run(raw, func() {
			s.Require().NoError(s.values.Update(func(values map[string]json.RawMessage) error {
				values[AssignmentsKey] = json.RawMessage(raw)
				return nil
			}))
			_, token, err := s.store.readAll()
			s.Error(err)
			committed, err := s.store.saveAll(nil, token)
			s.False(committed)
			s.Error(err)
			values, err := s.values.Read()
			s.Require().NoError(err)
			s.Equal(raw, string(values[AssignmentsKey]))
		})
	}
}
