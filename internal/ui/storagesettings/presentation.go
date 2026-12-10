package storagesettings

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"runix/internal/datadb"
	"runix/internal/datamaintenance"
)

func formatBytes(value int64) string {
	if value < 1024 {
		return fmt.Sprintf("%d B", value)
	}
	amount := float64(value)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB"} {
		amount /= 1024
		if amount < 1024 {
			return fmt.Sprintf("%.1f %s", amount, unit)
		}
	}
	return fmt.Sprintf("%.1f PiB", amount)
}

// Match the existing English interface's compact local date convention.
func storageTime(value time.Time) string {
	if value.IsZero() {
		return "Not available"
	}
	return value.Local().Format("Jan 2, 2006, 15:04")
}

func privatePath(path string) string {
	if path == "" {
		return "Not available"
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	relative, err := filepath.Rel(home, path)
	if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		if relative == "." {
			return "~"
		}
		return filepath.Join("~", relative)
	}
	return path
}

func privateText(text string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" && home != "/" {
		return strings.ReplaceAll(text, home+"/", "~/")
	}
	return text
}

func operationText(operation string) string {
	switch operation {
	case "refresh", "optimize", "preflight", "Checking free space":
		return "Checking storage…"
	case "collect":
		return "Removing unused images…"
	case "compact", "Compacting database":
		return "Compacting database…"
	case "confirm cleanup":
		return "Waiting for optimization confirmation"
	case "confirm compaction":
		return "Waiting for compaction confirmation"
	case "automatic":
		return "Saving maintenance settings…"
	default:
		return operation
	}
}

func maintenanceText(status datamaintenance.Status) string {
	if status.Pending {
		if status.Operation == "idle" {
			return "Automatic maintenance is running…"
		}
		return operationText(status.Operation)
	}
	if status.Deferred {
		return "Waiting for runix to be idle"
	}
	return "Idle"
}

func autoVacuum(mode int) string {
	switch mode {
	case 0:
		return "NONE"
	case 1:
		return "FULL"
	case 2:
		return "INCREMENTAL"
	default:
		return "Not available"
	}
}

func diagnostics(value state) string {
	var text strings.Builder
	fmt.Fprintf(&text, "Storage diagnostics\nDatabase path: %s\n", value.Path)
	if value.StatsReady {
		snapshot := value.Stats
		fmt.Fprintf(&text, "Main file: %s\nWAL: %s\nSHM: %s\nPhysical database size: %s\n",
			formatBytes(snapshot.MainBytes), formatBytes(snapshot.WALBytes), formatBytes(snapshot.SHMBytes),
			formatBytes(snapshot.PhysicalBytes()))
		fmt.Fprintf(&text, "Reusable space: %s\nPage size: %d B\nPages: %d\nFree pages: %d\nAuto-vacuum: %s\n",
			formatBytes(snapshot.ReusableBytes()), snapshot.PageSize, snapshot.PageCount, snapshot.FreePages,
			autoVacuum(snapshot.AutoVacuum))
		fmt.Fprintf(&text, "Images (logical): %s\nUnique images: %d\nActive notes: %d\nRecently deleted notes: %d\n",
			formatBytes(snapshot.MediaBytes), snapshot.MediaCount, snapshot.ActiveNotes, snapshot.TrashNotes)
		fmt.Fprintf(&text, "Snapshot: %s\n", snapshot.At.Local().Format(time.RFC3339))
		if value.StatsStale {
			text.WriteString("Snapshot is out of date.\n")
		}
	} else {
		text.WriteString("Storage statistics: Not available\n")
	}
	automatic := "Not available"
	if value.Ready {
		automatic = fmt.Sprintf("%t", value.Automatic)
	}
	fmt.Fprintf(&text, "Automatic maintenance: %s\nMaintenance: %s\nLast successful operation: %s\n",
		automatic, value.Maintenance, value.LastSuccess)
	if value.Status.Operation != "" {
		fmt.Fprintf(&text, "Last operation: %s\n", value.Status.Operation)
	}
	if value.Feedback != "" {
		fmt.Fprintf(&text, "Result: %s\n", value.Feedback)
	}
	if value.Error != "" {
		fmt.Fprintf(&text, "Error: %s\n", value.Error)
	}
	if value.Status.Error != "" && value.Status.Error != value.Error {
		fmt.Fprintf(&text, "Maintenance error: %s\n", privateText(value.Status.Error))
	}
	text.WriteString("Physical size includes the main database and its write log, not SHM.\n" +
		"Image storage is already included in the database size.\n" +
		"Reusable pages are inside the database, not free disk space or guaranteed savings.\n")
	return text.String()
}

func failureTitle(operation string) string {
	switch operation {
	case "refresh":
		return "Could not refresh storage statistics"
	case "collect":
		return "Could not remove unused images"
	case "compact":
		return "Could not compact the database"
	case "automatic":
		return "Could not save maintenance settings"
	default:
		return "Could not optimize storage."
	}
}

func messageWithReason(message, reason string) string {
	if message == "" {
		return reason
	}
	if reason == "" {
		return message
	}
	return message + " " + reason
}

func physicalResult(before, after datadb.Snapshot) string {
	if before.At.IsZero() || after.At.IsZero() {
		return ""
	}
	if saved := before.PhysicalBytes() - after.PhysicalBytes(); saved > 0 {
		return "Database size reduced by " + formatBytes(saved) + "."
	}
	return "Database size did not decrease."
}
