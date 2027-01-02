package compose

import (
	"slices"
	"strings"
)

// DiffLine is one line of a hunk. Type is context, remove or add.
type DiffLine struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Hunk is one group of changes with up to three equal lines around it.
type Hunk struct {
	Index int        `json:"index"`
	Lines []DiffLine `json:"lines"`
}

const (
	diffContext = 3
	// Above this size of the matrix, the changed region is one replacement.
	maxDiffCells = 500_000
)

// change replaces the old lines [oldFrom,oldTo) with the new lines [newFrom,newTo), or tells that they are equal.
type change struct {
	kind                           string
	oldFrom, oldTo, newFrom, newTo int
}

// Diff is ComposeDiff::hunks().
func Diff(current, latest string) []Hunk {
	old, new := diffLines(current), diffLines(latest)
	hunks := []Hunk{}
	for i, group := range groupChanges(diffChanges(old, new)) {
		hunk := Hunk{Index: i, Lines: []DiffLine{}}
		add := func(kind string, lines []string) {
			for _, line := range lines {
				hunk.Lines = append(hunk.Lines, DiffLine{kind, line})
			}
		}
		for _, c := range group {
			if c.kind == "equal" {
				add("context", old[c.oldFrom:c.oldTo])
				continue
			}
			add("remove", old[c.oldFrom:c.oldTo])
			add("add", new[c.newFrom:c.newTo])
		}
		hunks = append(hunks, hunk)
	}
	return hunks
}

// ApplyHunks is ComposeDiff::apply(): current with the accepted hunks of latest.
func ApplyHunks(current, latest string, accepted []int64) string {
	old, new := diffLines(current), diffLines(latest)
	var out []string
	hunk, inHunk := int64(-1), false
	for _, c := range diffChanges(old, new) {
		if c.kind == "equal" {
			inHunk = false
			out = append(out, old[c.oldFrom:c.oldTo]...)
			continue
		}
		if !inHunk {
			hunk++
			inHunk = true
		}
		if slices.Contains(accepted, hunk) {
			out = append(out, new[c.newFrom:c.newTo]...)
		} else {
			out = append(out, old[c.oldFrom:c.oldTo]...)
		}
	}
	return strings.Join(out, "\n") + "\n"
}

func diffLines(text string) []string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.TrimRight(text, "\n"))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func diffChanges(old, new []string) []change {
	prefix, suffix := 0, 0
	for prefix < len(old) && prefix < len(new) && old[prefix] == new[prefix] {
		prefix++
	}
	for suffix < len(old)-prefix && suffix < len(new)-prefix && old[len(old)-1-suffix] == new[len(new)-1-suffix] {
		suffix++
	}
	var out []change
	if prefix > 0 {
		out = append(out, change{"equal", 0, prefix, 0, prefix})
	}
	out = append(out, middleChanges(old, new, prefix, len(old)-suffix, prefix, len(new)-suffix)...)
	if suffix > 0 {
		out = append(out, change{"equal", len(old) - suffix, len(old), len(new) - suffix, len(new)})
	}
	return out
}

func middleChanges(old, new []string, oldFrom, oldTo, newFrom, newTo int) []change {
	rows, cols := oldTo-oldFrom, newTo-newFrom
	switch {
	case rows == 0 && cols == 0:
		return nil
	case rows == 0:
		return []change{{"insert", oldFrom, oldFrom, newFrom, newTo}}
	case cols == 0:
		return []change{{"delete", oldFrom, oldTo, newFrom, newFrom}}
	case rows*cols > maxDiffCells:
		return []change{{"replace", oldFrom, oldTo, newFrom, newTo}}
	}
	common := make([][]int, rows+1)
	for i := range common {
		common[i] = make([]int, cols+1)
	}
	for row := rows - 1; row >= 0; row-- {
		for col := cols - 1; col >= 0; col-- {
			if old[oldFrom+row] == new[newFrom+col] {
				common[row][col] = common[row+1][col+1] + 1
			} else {
				common[row][col] = max(common[row+1][col], common[row][col+1])
			}
		}
	}
	var out []change
	row, col := 0, 0
	for row < rows && col < cols {
		switch {
		case old[oldFrom+row] == new[newFrom+col]:
			firstRow, firstCol := row, col
			for row < rows && col < cols && old[oldFrom+row] == new[newFrom+col] {
				row, col = row+1, col+1
			}
			out = append(out, change{"equal", oldFrom + firstRow, oldFrom + row, newFrom + firstCol, newFrom + col})
		case common[row+1][col] >= common[row][col+1]:
			out = append(out, change{"delete", oldFrom + row, oldFrom + row + 1, newFrom + col, newFrom + col})
			row++
		default:
			out = append(out, change{"insert", oldFrom + row, oldFrom + row, newFrom + col, newFrom + col + 1})
			col++
		}
	}
	if row < rows {
		out = append(out, change{"delete", oldFrom + row, oldTo, newFrom + col, newFrom + col})
	}
	if col < cols {
		out = append(out, change{"insert", oldFrom + row, oldFrom + row, newFrom + col, newTo})
	}
	// A deletion before an insertion is a replacement.
	var merged []change
	for _, c := range out {
		if last := len(merged) - 1; last >= 0 && merged[last].kind == "delete" && c.kind == "insert" {
			merged[last] = change{"replace", merged[last].oldFrom, merged[last].oldTo, c.newFrom, c.newTo}
			continue
		}
		merged = append(merged, c)
	}
	return merged
}

func groupChanges(changes []change) (groups [][]change) {
	var group []change
	var before *change
	for _, c := range changes {
		if c.kind == "equal" {
			if group != nil {
				context := min(diffContext, c.oldTo-c.oldFrom)
				groups = append(groups, append(group, change{"equal", c.oldFrom, c.oldFrom + context, c.newFrom, c.newFrom + context}))
				group = nil
			}
			before = &c
			continue
		}
		if group == nil && before != nil {
			if context := min(diffContext, before.oldTo-before.oldFrom); context > 0 {
				group = append(group, change{"equal", before.oldTo - context, before.oldTo, before.newTo - context, before.newTo})
			}
		}
		group = append(group, c)
	}
	if group != nil {
		groups = append(groups, group)
	}
	return groups
}
