package search

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"runix/internal/frecency"
)

func rankingCatalog(size int) []Record {
	base := semanticCatalog()
	records := make([]Record, size)
	for n := range records {
		record := base[n%len(base)]
		record.ID = fmt.Sprintf("%05d/%s", n, record.ID)
		record.ProviderID, record.DisplayID, record.Type = "fixture", record.ID, "Application"
		record.Fields = append(slices.Clone(record.Fields),
			Field{Kind: FieldName, Value: record.Title},
			Field{Kind: FieldGenericName, Value: "Desktop Application"},
			Field{Kind: FieldKeyword, Value: "browser"},
			Field{Kind: FieldKeyword, Value: "work productivity tools"},
			Field{Kind: FieldComment, Value: "Open local documents and manage desktop projects"})
		records[n] = record
	}
	return records
}

// BenchmarkRanking is intentionally bounded with -benchtime=20x. Stages reuse the
// real matcher, heap offer and final comparator; no artificial full sort is timed.
func BenchmarkRanking(b *testing.B) {
	ctx := context.Background()
	for _, size := range []int{132} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			records := rankingCatalog(size)
			index := NewIndex(records, DefaultPolicy())
			personalization := Personalization{Frecency: make(map[string]frecency.Value, len(records))}
			for _, record := range records {
				personalization.Frecency[record.ID] = frecency.Value{Score: 5}
			}
			queryValues := make(map[string]float64, len(records))
			for _, record := range records {
				queryValues[record.ID] = 2
			}
			b.Run("query-preparation", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					index.prepareQuery("fire browser")
				}
			})
			full, distinct, tokens := index.prepareQuery("browser")
			scratch := scoreScratch{
				matrix: make([]tokenQuality, len(tokens)*index.maxFields), chosen: make([]tokenQuality, len(tokens)),
			}
			candidates := make([]candidate, 0, size)
			matchAll := func() {
				candidates = candidates[:0]
				for n := range tokens {
					tokens[n].distances = nil
				}
				for n := range index.records {
					item := &index.records[n]
					q, _, ok := index.scoreRecord(ctx, item, full, distinct, tokens, &scratch, false)
					if ok {
						candidates = append(candidates, candidate{item: item, quality: q, usage: true, textMatch: true})
					}
				}
			}
			b.Run("matching", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					matchAll()
				}
			})
			matchAll()
			heap := make(worstHeap, 0, index.policy.ResultLimit)
			b.Run("top-K", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					heap = heap[:0]
					for _, match := range candidates {
						heap.offer(match, index.policy.ResultLimit)
					}
				}
			})
			heap = heap[:0]
			for _, match := range candidates {
				heap.offer(match, index.policy.ResultLimit)
			}
			ordered := make([]candidate, len(heap))
			b.Run("final-sort", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					copy(ordered, heap)
					sortCandidates(ordered)
				}
			})
			for _, query := range []string{"code", "browser", "ffx", "fire browser", "zzzz"} {
				for _, mode := range []struct {
					name            string
					personalization Personalization
				}{
					{name: "no-personalization"},
					{name: "frecency", personalization: personalization},
					{name: "query-snapshot", personalization: Personalization{
						Frecency:      personalization.Frecency,
						QueryStrength: func(record Record) float64 { return queryValues[record.ID] },
					}},
				} {
					b.Run("search/"+query+"/"+mode.name, func(b *testing.B) {
						samples := make([]time.Duration, b.N)
						b.ReportAllocs()
						b.ResetTimer()
						for n := range b.N {
							start := time.Now()
							index.SearchWithUsage(ctx, query, mode.personalization)
							samples[n] = time.Since(start)
						}
						b.StopTimer()
						slices.Sort(samples)
						b.ReportMetric(float64(samples[(len(samples)*95-1)/100])/float64(time.Millisecond), "p95-ms")
					})
				}
			}
		})
	}
}
