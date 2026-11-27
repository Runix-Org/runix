//go:build devtools

package product

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"

	"runix/internal/search"
	"runix/internal/uidebug"
	"runix/internal/usage"
)

const rankingDiagnosticLimit = 10

// searchDiagnosticHandler reads one immutable worker input, never GUI state or a database.
// Ordinary snapshots and searches do not request, retain or publish ranking evidence.
func searchDiagnosticHandler(source *atomic.Pointer[catalogSearch], next uidebug.Handler) uidebug.Handler {
	return func(ctx context.Context, request uidebug.Request) (json.RawMessage, *uidebug.Error) {
		if request.Op != "action" || request.Target != "search-ranking" {
			return next(ctx, request)
		}
		if request.Action != "explain" {
			return nil, &uidebug.Error{Code: "unsupported_action", Message: "Use explain for ranking details"}
		}
		if search.DefaultPolicy().Normalize(request.Text) == "" {
			return nil, &uidebug.Error{Code: "empty_query", Message: "Enter a search query"}
		}
		nowMS := time.Now().UnixMilli()
		input := source.Load()
		if input == nil || input.catalog == nil {
			return nil, &uidebug.Error{Code: "not_ready", Message: "Wait for the search catalog"}
		}
		aliasQuery, _ := usage.NormalizeAliasQuery(request.Text)
		rows, explanations := input.catalog.Explain(
			ctx, request.Text, aliasQuery.Key,
			search.Personalization{
				Counts: input.history.Counts, Frecency: input.history.Frecency, NowMS: nowMS,
			}, input.alias,
		)
		if ctx.Err() != nil {
			return nil, &uidebug.Error{Code: "canceled", Message: "The ranking request was canceled"}
		}
		result := struct {
			CatalogGeneration uint64               `json:"catalog_generation"`
			Count             int                  `json:"count"`
			Limit             int                  `json:"limit"`
			Explanations      []search.Explanation `json:"explanations"`
		}{
			input.catalog.Generation(), len(rows), rankingDiagnosticLimit,
			explanations[:min(len(explanations), rankingDiagnosticLimit)],
		}
		data, err := json.Marshal(result)
		if err != nil {
			return nil, &uidebug.Error{Code: "encode_failed", Message: "Could not encode ranking details"}
		}
		// Leave room for the transport envelope. Do not silently truncate field evidence.
		if len(data) > uidebug.MaxMessage-1024 {
			return nil, &uidebug.Error{Code: "response_too_large", Message: "The ranking details are too large"}
		}
		return data, nil
	}
}
