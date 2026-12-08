package hotkeysettings

import (
	"context"
	"encoding/json"

	"runix/internal/waylandhotkey"
)

func (s *controllerSuite) TestInvalidAssignmentsBlockSaveAndRemove() {
	for _, data := range []string{
		`[{"action":"toggle","keysym":112,"modifiers":8,"unexpected":true}]`,
		`[{"action":"toggle"}]`,
	} {
		s.Run(data, func() {
			c, backend := newTestController(s.T())
			s.Require().NoError(c.preferences.Update(func(values map[string]json.RawMessage) error {
				values[AssignmentsKey] = json.RawMessage(data)
				return nil
			}))
			c.refresh()
			s.NotEmpty(c.snapshot.Error)
			for _, action := range []string{"apply", "remove"} {
				c.Run(context.Background(), UICommand{Action: "candidate", Combination: combo('p')})
				result := c.Run(context.Background(), UICommand{Action: action})
				s.False(result.Completed)
				s.NotEmpty(result.Error)
				persisted := rawAssignments(s.T(), c.preferences)
				s.Equal(json.RawMessage(data), persisted)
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
	missing := testAssignment("missing", combo('x'))
	s.NoError(missing.Validate(), "structurally valid targets remain saved when unavailable")
	s.Error((Assignment{
		ID: "invalid", Action: "command", ProviderID: "Bad provider", ItemID: "item",
		Preferred: trigger(combo('x')), Enabled: true, Activation: "press",
	}).Validate())
	for _, id := range []string{"notes-search", "notes-create", "notes-open-last"} {
		s.NoError(testAssignment(id, combo('n')).Validate())
	}
	s.Equal("runix:command:5:runix:8:settings", testAssignment("settings", combo('p')).ID)
	s.Equal("runix:command:5:runix:9:translate", testAssignment("translate", combo('p')).ID)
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
