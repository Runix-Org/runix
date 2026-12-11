package hotkeysettings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
	"runix/internal/datadb"
	"runix/internal/launchable"
	"runix/internal/preferences"
)

type retirementSuite struct{ suite.Suite }

func TestRetirementSuite(t *testing.T) { suite.Run(t, new(retirementSuite)) }

func seedDataAssignments(t *testing.T, data *datadb.Store, assignments []Assignment) {
	t.Helper()
	encoded, err := json.Marshal(assignments)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := data.Write(ctx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx,
			"INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
			AssignmentsKey, string(encoded))
		return execErr
	}); err != nil {
		t.Fatal(err)
	}
}

func (s *retirementSuite) TestRetirementPreservesUnrelatedAssignmentsAndInvalidatesActivation() {
	ctx := context.Background()
	root := s.T().TempDir()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: root, Home: root})
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = data.Close(ctx) })
	values := preferences.NewDatabase(data)
	retired := assigned("command", "runix", "group-1", 'g')
	unrelated := assigned("command", "runix", "group-2", 'u')
	seedDataAssignments(s.T(), data, []Assignment{retired, unrelated})
	backend := &testBackend{events: make(chan Event, 8)}
	binding := &testBinding{id: 1, valid: true}
	backend.results = []requestResult{{binding: binding}}
	controller := NewController(backend, values)
	s.T().Cleanup(controller.Close)
	controller.refresh()
	controller.dispatch = func(Assignment, ActivationContext, func() bool) {
		s.Fail("retired shortcut must not dispatch")
	}
	controller.Run(ctx, UICommand{Action: "startup", Hidden: true})
	completePending(controller, controller.Snapshot())
	s.True(binding.Valid())
	identity := launchable.Identity{ProviderID: retired.ProviderID, ItemID: retired.ItemID}
	committed, retireErr := controller.Retire(ctx, identity, func(hook func(context.Context, *sql.Tx) error) error {
		return data.Write(ctx, func(tx *sql.Tx) error { return hook(ctx, tx) })
	})
	s.True(committed)
	s.NoError(retireErr)
	s.False(binding.Valid())
	stored, _, readErr := controller.store.readAll()
	s.NoError(readErr)
	s.Equal([]Assignment{unrelated}, stored)
	controller.Observe(ctx, Event{BindingID: retired.ID, Phase: "pressed", Binding: binding})
	s.Equal(1, binding.closed)
}

func (s *retirementSuite) TestFailedRetirementDoesNotClaimDeletion() {
	controller, _ := newTestController(s.T())
	retired := assigned("command", "runix", "group-fail", 'f')
	seedAssignments(s.T(), controller, []Assignment{retired})
	identity := launchable.Identity{ProviderID: retired.ProviderID, ItemID: retired.ItemID}
	wantErr := errors.New("group transaction failed")
	committed, err := controller.Retire(context.Background(), identity,
		func(func(context.Context, *sql.Tx) error) error { return wantErr })
	s.False(committed)
	s.ErrorIs(err, wantErr)
	s.False(controller.isRetired(retired))
	stored, _, readErr := controller.store.readAll()
	s.NoError(readErr)
	s.Equal([]Assignment{retired}, stored)
}

func (s *retirementSuite) TestUnreadableAssignmentsAbortSharedTransaction() {
	ctx := context.Background()
	root := s.T().TempDir()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: root, Home: root})
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = data.Close(ctx) })
	identity := launchable.Identity{ProviderID: "runix", ItemID: "group-bad"}
	before := "[{}]"
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx,
			"INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
			AssignmentsKey, before)
		return execErr
	}))
	committed, err := false, data.Write(ctx, func(tx *sql.Tx) error {
		return RetireAssignmentTx(ctx, tx, identity)
	})
	s.False(committed)
	s.Error(err)
	var after string
	s.Require().NoError(data.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", AssignmentsKey).Scan(&after)
	}))
	s.Equal(before, after)
}

func (s *retirementSuite) TestRetirementTxRejectsMalformedJsonAndPreservesOtherRows() {
	ctx := context.Background()
	root := s.T().TempDir()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: root, Home: root})
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = data.Close(ctx) })
	target := assigned("command", "runix", "group-tx", 't')
	other := assigned("command", "runix", "group-kept", 'k')
	encoded, err := json.Marshal([]Assignment{target, other})
	s.Require().NoError(err)
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx,
			"INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value",
			AssignmentsKey, string(encoded))
		return execErr
	}))
	s.Require().NoError(data.Write(ctx, func(tx *sql.Tx) error {
		return RetireAssignmentTx(ctx, tx,
			launchable.Identity{ProviderID: target.ProviderID, ItemID: target.ItemID})
	}))
	var stored string
	s.Require().NoError(data.Read(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", AssignmentsKey).Scan(&stored)
	}))
	got, err := decodeAssignments([]byte(stored))
	s.Require().NoError(err)
	s.Equal([]Assignment{other}, got)
}

func (s *retirementSuite) TestRetirementDropsLateBackendCompletion() {
	ctx := context.Background()
	root := s.T().TempDir()
	data, err := datadb.Open(ctx, datadb.Environment{DataHome: root, Home: root})
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = data.Close(ctx) })
	values := preferences.NewDatabase(data)
	target := assigned("command", "runix", "late-group", 'l')
	seedDataAssignments(s.T(), data, []Assignment{target})
	started, release := make(chan struct{}), make(chan struct{})
	binding := &testBinding{id: 2, valid: true}
	backend := &testBackend{events: make(chan Event, 8), results: []requestResult{{binding: binding}}}
	backend.afterRequest = func() { close(started); <-release }
	controller := NewController(backend, values)
	s.T().Cleanup(controller.Close)
	controller.refresh()
	controller.Run(ctx, UICommand{Action: "startup", Hidden: true})
	<-started
	identity := launchable.Identity{ProviderID: target.ProviderID, ItemID: target.ItemID}
	committed, retireErr := controller.Retire(ctx, identity, func(hook func(context.Context, *sql.Tx) error) error {
		return data.Write(ctx, func(tx *sql.Tx) error { return hook(ctx, tx) })
	})
	s.True(committed)
	s.NoError(retireErr)
	close(release)
	controller.Complete(<-controller.Completions())
	<-controller.tail
	s.Empty(controller.assignments)
}
