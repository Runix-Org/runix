package hotkeysettings

import (
	"context"
	"os"
	"path/filepath"

	"runix/internal/waylandhotkey"
)

func (s *controllerSuite) TestInvalidAssignmentsBlockSaveAndRemove() {
	for _, data := range []string{
		`{"version":3,"assignments":[{"action":"toggle","keysym":112,"modifiers":8,"unexpected":true}]}`,
		`{"version":1,"assignments":[]}`,
		`{"version":2,"assignments":[{"action":"toggle","keysym":112,"modifiers":8}]}`,
		`{"version":4,"assignments":[{"action":"toggle"}]}`,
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

func (s *controllerSuite) TestCollectionRejectsDuplicateTargetsAndTriggers() {
	a := testAssignment("settings", combo('p'))
	b := testAssignment("translate", combo('q'))
	s.Error(validateAssignments([]Assignment{
		a,
		testAssignment("settings", combo('r')),
	}))
	b.Preferred = trigger(combo('p'))
	s.Error(validateAssignments([]Assignment{a, b}))
	b.Enabled = false
	s.NoError(validateAssignments([]Assignment{a, b}), "disabled preferences do not own an active chord")
	s.Error((Assignment{
		ID: "runix:command:runix:translate", Action: "command", ProviderID: "runix", ItemID: "missing",
		Preferred: trigger(combo('x')), Enabled: true, Activation: "press",
	}).Validate())
	for _, id := range []string{"notes-search", "notes-create", "notes-open-last"} {
		s.NoError(testAssignment(id, combo('n')).Validate())
	}
}

func testAssignment(item string, combination waylandhotkey.Combination) Assignment {
	assignment := Assignment{
		Action: "command", ProviderID: "runix", ItemID: item,
		Preferred: trigger(combination), Enabled: true, Activation: "press",
	}
	assignment.ID = assignment.BindingID()
	return assignment
}

func trigger(combination waylandhotkey.Combination) *waylandhotkey.Trigger {
	return &waylandhotkey.Trigger{Kind: waylandhotkey.TriggerKeyboard, Keyboard: combination}
}
