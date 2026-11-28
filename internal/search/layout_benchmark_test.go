package search

import (
	"context"
	"slices"
	"testing"
	"time"
)

// BenchmarkLayout compares the additional fallback pass on the existing metadata fixture.
// Use -benchtime=20x: the reported p95 is a bounded sample, not a latency guarantee.
func BenchmarkLayout(b *testing.B) {
	records := rankingCatalog(132)
	for _, query := range []string{"ашкуащч", "rfkmrekznjh", "zzzz", "fire"} {
		b.Run(query, func(b *testing.B) {
			for _, enabled := range []bool{false, true} {
				name := "literal"
				if enabled {
					name = "layout"
				}
				b.Run(name, func(b *testing.B) {
					policy := DefaultPolicy()
					policy.LayoutEnabled = enabled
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
}

// BenchmarkLayoutCancellation cancels real active work on the same prepared metadata shape.
func BenchmarkLayoutCancellation(b *testing.B) {
	index := NewIndex(rankingCatalog(10000), DefaultPolicy())
	samples := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for range b.N {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			index.SearchWithUsage(ctx, "ашкуащч", Personalization{})
			close(done)
		}()
		time.Sleep(time.Millisecond)
		start := time.Now()
		cancel()
		<-done
		samples = append(samples, time.Since(start))
	}
	b.StopTimer()
	slices.Sort(samples)
	b.ReportMetric(float64(samples[(len(samples)*95-1)/100].Nanoseconds()), "cancel-p95-ns")
}
