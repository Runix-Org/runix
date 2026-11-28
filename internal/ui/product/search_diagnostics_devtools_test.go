//go:build devtools

package product

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/launchable"
	"runix/internal/runixcommands"
	"runix/internal/search"
	"runix/internal/uidebug"
	"runix/internal/usage"
)

type rankingDiagnosticSuite struct{ suite.Suite }

func TestRankingDiagnosticSuite(t *testing.T) { suite.Run(t, new(rankingDiagnosticSuite)) }

func (s *rankingDiagnosticSuite) TestEvidenceRequiresExplicitRequestAndKeepsCommittedInput() {
	ctx := context.Background()
	registry, err := launchable.NewRegistry(runixcommands.NewProvider())
	s.Require().NoError(err)
	defer registry.Close()
	s.Require().NoError(registry.Start(ctx, func(launchable.Update) {}))
	owner := launchable.Identity{ProviderID: "runix", ItemID: "notifications-history"}
	s.Require().Eventually(func() bool {
		_, _, available := registry.Catalog().Lookup(owner.String())
		return available && !registry.Catalog().Loading()
	}, time.Second, time.Millisecond)
	input := &catalogSearch{
		catalog: registry.Catalog(), history: &usage.Snapshot{},
		aliases: map[launchable.Identity]search.Alias{owner: {Key: "settings", Length: 8}},
	}
	var source atomic.Pointer[catalogSearch]
	source.Store(input)
	ordinaryCalls := 0
	handler := searchDiagnosticHandler(&source, func(
		context.Context, uidebug.Request,
	) (json.RawMessage, *uidebug.Error) {
		ordinaryCalls++
		return json.RawMessage(`{"ordinary":true}`), nil
	})
	ordinary, problem := handler(ctx, uidebug.Request{Op: "snapshot"})
	s.Require().Nil(problem)
	s.JSONEq(`{"ordinary":true}`, string(ordinary), "ordinary inspection must not publish query evidence")
	s.Equal(1, ordinaryCalls)
	request := uidebug.Request{Op: "action", Target: "search-ranking", Action: "explain", Text: "settings"}
	data, problem := handler(ctx, request)
	s.Require().Nil(problem)
	var result struct {
		Count        int                  `json:"count"`
		Explanations []search.Explanation `json:"explanations"`
	}
	s.Require().NoError(json.Unmarshal(data, &result))
	rows, expected := input.catalog.Explain(
		ctx, request.Text, "settings", search.Personalization{NowMS: 0}, input.alias,
	)
	s.Require().NotEmpty(rows)
	s.Equal(owner.String(), rows[0].ID, "the committed exact alias wins over an exact title")
	s.Equal(len(rows), result.Count)
	s.Equal(expected, result.Explanations)
	s.Same(input, source.Load(), "inspection must not replace the search worker input")
	s.Equal(1, ordinaryCalls, "explicit ranking evidence is not added to routine snapshots")
	request.Text = "zzzzzzzzzzzzzzzzzzzz"
	data, problem = handler(ctx, request)
	s.Require().Nil(problem)
	s.Require().NoError(json.Unmarshal(data, &result))
	s.Zero(result.Count)
	s.Empty(result.Explanations)
	request.Text = "   "
	_, problem = handler(ctx, request)
	s.Require().NotNil(problem)
	s.Equal("empty_query", problem.Code)
	request.Text = "settings"
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, problem = handler(canceled, request)
	s.Require().NotNil(problem)
	s.Equal("canceled", problem.Code)
}
