package phpvalue

import "testing"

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
			if got := CompareVersions(row.version, other); got != map[rune]int{'<': -1, '=': 0, '>': 1}[sign] {
				t.Errorf("%q and %q: got %d, want %c", row.version, other, got, sign)
			}
			if back := CompareVersions(other, row.version); back != -CompareVersions(row.version, other) {
				t.Errorf("%q and %q: the order is not symmetric", other, row.version)
			}
		}
	}
}
