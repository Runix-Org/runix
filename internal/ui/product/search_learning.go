package product

import (
	"runix/internal/launchable"
	"runix/internal/querykey"
	"runix/internal/search"
	"runix/internal/ui/searchview"
	"runix/internal/usage"
)

// rootSearchQuery authorizes learning only from the accepted permanent result projection.
func rootSearchQuery(captured searchview.Activation, history *usage.Session) launchable.QueryContext {
	record := captured.Record
	if captured.Scope != launchable.ScopeAll || record.ProviderID == "" || record.DisplayID == "" ||
		record.Section != "" || record.AliasMatch != search.NoAliasMatch ||
		record.RelevanceClass < 3 || record.RelevanceClass > 7 || captured.QueryRevision == 0 ||
		captured.ProjectionRevision == 0 {
		return launchable.QueryContext{}
	}
	key, eligible := querykey.Prepare(captured.Query)
	if !eligible {
		return launchable.QueryContext{}
	}
	return launchable.QueryContext{
		Key: key, QueryRevision: captured.QueryRevision, ProjectionRevision: captured.ProjectionRevision,
		EventRevision: history.NextLearningRevision(), RelevanceClass: record.RelevanceClass,
		Repair: record.Repair || record.RepairKind != "", RepairKind: record.RepairKind,
	}
}

// Pending and failed mutations keep the committed ranking input unchanged.
func learningCommittedChange(before, after *usage.LearningSnapshot) bool {
	if after == nil {
		return before != nil
	}
	return before == nil || before.Known() != after.Known() || before.Revision() != after.Revision()
}
