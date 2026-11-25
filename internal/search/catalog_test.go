package search

import (
	"context"
	"fmt"
	"testing"
)

// semanticCatalog is shared by matching regressions and bounded index/search measurements.
func semanticCatalog() []Record {
	return []Record{
		{ID: "firefox", Title: "Firefox", Fields: []Field{
			{Kind: FieldName, Value: "Firefox"},
			{Kind: FieldGenericName, Value: "Web Browser"},
			{Kind: FieldKeyword, Value: "Internet"},
			{Kind: FieldComment, Value: "Browse private web pages"},
		}},
		{ID: "code", Title: "Visual Studio Code"},
		{ID: "network", Title: "NetworkManager"},
		{ID: "calculator", Title: "Калькулятор", Fields: []Field{
			{Kind: FieldName, Value: "Calculator"},
			{Kind: FieldName, Value: "Калькулятор"},
		}},
		{ID: "c", Title: "C"},
		{ID: "cpp", Title: "C++"},
		{ID: "csharp", Title: "C#"},
		{ID: "obs", Title: "OBS Studio"},
		{ID: "obsidian", Title: "Obsidian"},
		{ID: "clipboard", Title: "Буфер История"},
		{ID: "cafe", Title: "Café"},
	}
}

func BenchmarkSemantic(b *testing.B) {
	base := semanticCatalog()
	records := make([]Record, 0, len(base)*12)
	for n := range 12 {
		for _, record := range base {
			record.ID = fmt.Sprintf("%d/%s", n, record.ID)
			records = append(records, record)
		}
	}
	b.Run("prepare", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			NewIndex(records, DefaultPolicy())
		}
	})
	index := NewIndex(records, DefaultPolicy())
	for _, query := range []string{"fire", "ffx", "vsc", "nm", "fire browser", "буф ист", "x", "zzzz"} {
		b.Run(query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				index.Search(context.Background(), query)
			}
		})
	}
}
