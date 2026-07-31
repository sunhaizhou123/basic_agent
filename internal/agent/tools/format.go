package tools

import "time"

// formatTime converts a Unix timestamp (seconds) to a human-readable string.
// Returns "" for zero values.
func formatTime(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).Format("2006-01-02 15:04:05")
}
