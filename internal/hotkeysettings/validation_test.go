package hotkeysettings

import (
	"context"
	"os"
	"path/filepath"
)

func (s *controllerSuite) TestInvalidAssignmentsBlockSaveAndRemove() {
	for _, data := range []string{
		`{"version":2,"assignments":[{"action":"toggle","keysym":112,"modifiers":8,"unexpected":true}]}`,
		`{"version":2,"assignments":[{"action":"toggle","keysym":112,"modifiers":8,"provider_id":""}]}`,
		`{"version":4,"assignments":[]}`,
	} {
		s.Run(data, func() {
			c, backend := newTestController(s.T())
			s.Require().NoError(os.MkdirAll(filepath.Dir(c.store.path), 0o700))
			s.Require().NoError(os.WriteFile(c.store.path, []byte(data), 0o600))
			c.refresh()
			s.NotEmpty(c.snapshot.Error)
			for _, action := range []string{"apply", "remove"} {
				c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('p')})
				result := c.Run(context.Background(), UICommand{Action: action})
				s.False(result.Completed)
				s.NotEmpty(result.Error)
				preserved, err := os.ReadFile(c.store.path)
				s.Require().NoError(err)
				s.Equal(data, string(preserved))
			}
			s.Empty(backend.requests, "invalid saved data must not register a replacement shortcut")
		})
	}
}

func (s *controllerSuite) TestV2ReadDoesNotRewriteAndNextMutationWritesV3() {
	c, _ := newTestController(s.T())
	data := []byte(`{"version":2,"assignments":[{"action":"toggle","keysym":112,"modifiers":8}]}`)
	s.Require().NoError(os.MkdirAll(filepath.Dir(c.store.path), 0o700))
	s.Require().NoError(os.WriteFile(c.store.path, data, 0o600))
	assignments, _, err := c.store.readAll()
	s.Require().NoError(err)
	s.Equal([]Assignment{{Action: "toggle", Combination: combo('p')}}, assignments)
	afterRead, err := os.ReadFile(c.store.path)
	s.Require().NoError(err)
	s.Equal(data, afterRead)
	_, err = c.store.saveAll(assignments)
	s.Require().NoError(err)
	afterWrite, err := os.ReadFile(c.store.path)
	s.Require().NoError(err)
	s.Contains(string(afterWrite), `"version": 3`)
}

func (s *controllerSuite) TestCollectionRejectsDuplicateTargetsAndChords() {
	a := Assignment{Action: "command", ProviderID: "runix", ItemID: "settings", Combination: combo('p')}
	b := Assignment{Action: "command", ProviderID: "runix", ItemID: "translate", Combination: combo('q')}
	s.Error(validateAssignments([]Assignment{
		a,
		{Action: "command", ProviderID: "runix", ItemID: "settings", Combination: combo('r')},
	}))
	b.Combination = a.Combination
	s.Error(validateAssignments([]Assignment{a, b}))
	s.Error((Assignment{Action: "command", ProviderID: "runix", ItemID: "missing", Combination: combo('x')}).Validate())
}
