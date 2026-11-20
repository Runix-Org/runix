package notificationview

import (
	"fmt"
	"strings"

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

func newDetailSnapshot(entry notifications.Entry, missing bool) *detailSnapshot {
	state := map[notifications.Severity]string{
		notifications.Info: "Information", notifications.Success: "Success",
		notifications.Warning: "Warning", notifications.Error: "Error", notifications.Progress: "In progress",
	}[entry.Severity]
	if entry.Severity == notifications.Progress && entry.Progress != nil {
		state += fmt.Sprintf(" (%.0f%%)", *entry.Progress*100)
	}
	metadata := fmt.Sprintf("Type: %s\nSource: %s\nTime: %s\nOccurrences: %d", state, entry.Source,
		entry.CreatedAt.Local().Format("2006-01-02 15:04:05 MST (Z07:00)"), entry.Count)
	if !entry.CompletedAt.IsZero() {
		metadata += "\nCompleted: " + entry.CompletedAt.Local().Format("2006-01-02 15:04:05 MST (Z07:00)")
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
func DetailText(entry notifications.Entry) string {
	detail := newDetailSnapshot(entry, false)
	text := MessageText(entry) + "\n\n" + detail.Metadata
	if detail.Technical != "" {
		text += "\n\nTechnical details\n" + detail.Technical
	}
	return text
}
