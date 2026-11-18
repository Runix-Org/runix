package hotkeysettings

import (
	"context"
	"os"
	"path/filepath"
)

func (s *controllerSuite) TestInvalidAssignmentsBlockSaveAndRemove() {
	for _, data := range []string{
		`{"version":2,"assignments":[{"action":"toggle","keysym":112,"modifiers":8,"unexpected":true}]}`,
		`{"version":3,"assignments":[]}`,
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
