package search

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// BenchmarkTypoFallback uses the shared deterministic catalog; run with -benchtime=20x.
func BenchmarkTypoFallback(b *testing.B) {
	for _, size := range []int{132, 10000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			records := rankingCatalog(size)
			for _, query := range []string{"fire", "friefox", "zzzz"} {
				b.Run(query, func(b *testing.B) {
					for _, enabled := range []bool{false, true} {
						name := "literal"
						if enabled {
							name = "repair"
						}
						b.Run(name, func(b *testing.B) {
							policy := DefaultPolicy()
							policy.Typo.Enabled = enabled
							index := NewIndex(records, policy)
							samples := make([]time.Duration, 0, b.N)
							b.ReportAllocs()
							b.ResetTimer()
							for range b.N {
								start := time.Now()
								index.SearchWithUsage(context.Background(), query, Personalization{})
								samples = append(samples, time.Since(start))
							}
							b.StopTimer()
							slices.Sort(samples)
							b.ReportMetric(float64(samples[(len(samples)*95-1)/100].Nanoseconds()), "p95-ns")
						})
					}
				})
			}
		})
	}
}
