package vulnerabilities

import (
	"testing"
	"time"
)

func TestAgoUsesTheLargestCalendarUnit(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	for at, want := range map[string]string{
		"2026-02-27T12:00:00Z": "2 days ago", "2026-02-22T12:00:00Z": "1 week ago", "2026-02-02T12:00:00Z": "3 weeks ago",
		"2026-02-01T12:00:00Z": "1 month ago", "2025-03-01T12:00:01Z": "11 months ago", "2025-03-01T12:00:00Z": "1 year ago", "2024-02-29T12:00:00Z": "2 years ago",
	} {
		parsed, _ := time.Parse(time.RFC3339, at)
		if got := ago(parsed, now); got != want {
			t.Errorf("%s: got %q, want %q", at, got, want)
		}
	}
}
