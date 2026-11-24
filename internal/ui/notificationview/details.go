package notificationview

import (
	"fmt"
	"strings"

	"runix/internal/formattinglocale"
	"runix/internal/notifications"
)

type detailSnapshot struct {
	notifications.Entry
	Metadata  string `json:"metadata"`
	Technical string `json:"technical"`
	Missing   bool   `json:"missing"`
}

// MessageText returns the user-facing clipboard content without technical metadata.
func MessageText(entry notifications.Entry) string {
	if entry.Message == "" {
		return entry.Title
	}
	return entry.Title + "\n\n" + entry.Message
}

func newDetailSnapshot(entry notifications.Entry, missing bool, format formattinglocale.Formatter) *detailSnapshot {
	state := map[notifications.Severity]string{
		notifications.Info: "Information", notifications.Success: "Success",
		notifications.Warning: "Warning", notifications.Error: "Error", notifications.Progress: "In progress",
	}[entry.Severity]
	if entry.Severity == notifications.Progress && entry.Progress != nil {
		state += " (" + format.Percent(*entry.Progress, 0) + ")"
	}
	metadata := fmt.Sprintf("Type: %s\nSource: %s\nTime: %s\nOccurrences: %s", state, entry.Source,
		format.DateTime(entry.CreatedAt.Local(), true), format.Unsigned(entry.Count))
	if !entry.CompletedAt.IsZero() {
		metadata += "\nCompleted: " + format.DateTime(entry.CompletedAt.Local(), true)
	}
	parts := make([]string, 0, 3)
	if entry.Code != "" {
		parts = append(parts, "Error code: "+entry.Code)
	}
	for _, text := range []string{entry.Details, entry.SessionDetails} {
		if text != "" {
			parts = append(parts, text)
		}
	}
	return &detailSnapshot{Entry: entry, Metadata: metadata, Technical: strings.Join(parts, "\n\n"), Missing: missing}
}

// DetailText returns the complete readable clipboard content, including available diagnostics.
func DetailText(entry notifications.Entry, format formattinglocale.Formatter) string {
	detail := newDetailSnapshot(entry, false, format)
	text := MessageText(entry) + "\n\n" + detail.Metadata
	if detail.Technical != "" {
		text += "\n\nTechnical details\n" + detail.Technical
	}
	return text
}
