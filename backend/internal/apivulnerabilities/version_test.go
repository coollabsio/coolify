package apivulnerabilities

import (
	"testing"
	"time"
)

// Each row compares a version with all versions of the rows below it. The signs come from version_compare() of PHP.
func TestCompareVersionsMatchesPHP(t *testing.T) {
	rows := []struct{ version, signs string }{
		{"1.0", "<>>>>><<<>><<<<>><><<"},
		{"1.0.0", ">>>>><<<>><<<<>><><<"},
		{"1.0-rc1", "<>>><<<>><<<<>><><<"},
		{"1.0RC2", ">>><<<>><<<<>><><<"},
		{"1.0-dev", "<<<<<>><<<<>><><<"},
		{"1.0a", "<<<<>><<<<>><><<"},
		{"1.0b2", "<<<>><<<<>><><<"},
		{"1.0p1", "<<>><<<<>><><<"},
		{"1.0pl2", "<>><<<<>><><<"},
		{"2:1.0", ">><<>>>>>><>"},
		{"1.0~deb1", "><<<<>><><<"},
		{"1.0+git", "<<<<>><=<<"},
		{"10.2", ">>>>>>><>"},
		{"9.10", ">>>>>><>"},
		{"1.1.1w-r0", "<>><><<"},
		{"1.1.1x-r1", ">><><<"},
		{"", "<<<<<"},
		{"0", "<<<<"},
		{"1..2", "><<"},
		{"1.0foo", "<<"},
		{"2024.01.02", ">"},
		{"1-2_3", ""},
	}
	for i, row := range rows {
		for j, sign := range row.signs {
			other := rows[i+1+j].version
			if got := compareVersions(row.version, other); got != map[rune]int{'<': -1, '=': 0, '>': 1}[sign] {
				t.Errorf("%q and %q: got %d, want %c", row.version, other, got, sign)
			}
			if back := compareVersions(other, row.version); back != -compareVersions(row.version, other) {
				t.Errorf("%q and %q: the order is not symmetric", other, row.version)
			}
		}
	}
}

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
