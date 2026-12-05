package preferences_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/preferences"
	"runix/internal/usage"
)

type databaseSuite struct {
	suite.Suite
	data, state *preferences.Database
}

func TestDatabaseSuite(t *testing.T) { suite.Run(t, new(databaseSuite)) }

func (s *databaseSuite) SetupTest() {
	root := s.T().TempDir()
	data, err := datadb.Open(context.Background(), datadb.Environment{DataHome: filepath.Join(root, "data")})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(data.Close(context.Background())) })
	state, err := usage.Open(context.Background(), usage.Environment{StateHome: filepath.Join(root, "state")})
	s.Require().NoError(err)
	s.T().Cleanup(func() { s.NoError(state.Close(context.Background())) })
	s.data = preferences.NewDatabase(data)
	s.state = preferences.NewDatabase(state)
}

func (s *databaseSuite) values(store preferences.Values) map[string]json.RawMessage {
	values, err := store.Read()
	s.Require().NoError(err)
	return values
}

func (s *databaseSuite) TestDataAndStateSettingsRemainIndependent() {
	s.Require().NoError(s.data.Update(func(values map[string]json.RawMessage) error {
		values["interface_scale_percent"] = json.RawMessage("150")
		values["content_language"] = json.RawMessage(`"ru"`)
		return nil
	}))
	s.Require().NoError(s.state.Update(func(values map[string]json.RawMessage) error {
		values["currency_update_metadata"] = json.RawMessage(`{"sources":{}}`)
		return nil
	}))
	s.Equal(map[string]json.RawMessage{
		"interface_scale_percent": json.RawMessage("150"), "content_language": json.RawMessage(`"ru"`),
	}, s.values(s.data))
	s.Equal(map[string]json.RawMessage{
		"currency_update_metadata": json.RawMessage(`{"sources":{}}`),
	}, s.values(s.state))
}

func (s *databaseSuite) TestInvalidSqlUpdateRollsBackOtherChanges() {
	s.Require().NoError(s.data.Update(func(values map[string]json.RawMessage) error {
		values["content_language"] = json.RawMessage(`"de"`)
		values["future"] = json.RawMessage(`{"keep":true}`)
		return nil
	}))
	before := s.values(s.data)
	s.Error(s.data.Update(func(values map[string]json.RawMessage) error {
		delete(values, "content_language")
		values["future"] = json.RawMessage(`broken`)
		return nil
	}))
	s.Equal(before, s.values(s.data))
}
