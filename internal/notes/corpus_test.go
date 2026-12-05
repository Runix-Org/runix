package notes

import (
	"fmt"
	"strings"
)

// syntheticCorpus creates reproducible readable Markdown sized between 1 and 10 KiB per note.
func syntheticCorpus(count int) []Note {
	notes := make([]Note, count)
	for i := range notes {
		var content strings.Builder
		fmt.Fprintf(&content, "# Synthetic note %05d\n\n", i)
		fmt.Fprintf(&content, "Configuration: go.mod /etc/hosts df -h RU русский English\n\n")
		for content.Len() < 1024+(i%10)*1024 {
			fmt.Fprintf(&content,
				"Note %05d has a stable technical corpus with quotes \"literal\", wildcard * and punctuation. "+
					"Пример текста и полезная информация для поиска.\n\n", i)
		}
		notes[i] = Note{
			ID:      fmt.Sprintf("00000000-0000-4000-8000-%012x", i),
			Content: content.String(), Title: fmt.Sprintf("Synthetic note %05d", i),
			CreatedMS: int64(i + 1), UpdatedMS: int64(i + 1), Revision: 1,
		}
	}
	return notes
}
