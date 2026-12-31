package gitevents

import (
	"strings"
	"testing"
)

func TestMatchPaths(t *testing.T) {
	for _, c := range []struct {
		patterns, file string
		want           bool
	}{
		{"api/**", "api/a/b.go", true},
		{"api/**", "apis/a.go", false},
		{"*.md", "readme.md", true},
		{"*.md", "docs/readme.md", false},
		{"**/*.md", "docs/a/readme.md", true},
		{"api/**\n!api/docs/**", "api/docs/a.md", false},
		{"api/**\n!api/docs/**\napi/docs/keep.md", "api/docs/keep.md", true},
		{"!docs/**", "src/main.go", true},
		{"!docs/**", "docs/a.md", false},
		{"src/?.go", "src/a.go", true},
		{"src/?.go", "src/ab.go", false},
		{"src/[ab].go", "src/b.go", true},
		{"src/[!ab].go", "src/b.go", false},
		{"0", "0", false},
		{"**/*.go", "root.go", true},
		{"src/[!ab]?.go", "src/c1.go", true},
		{"docs/[z-a]", "docs/a", false},
		{"docs/[unclosed", "docs/[unclosed", true},
	} {
		if got := matchPaths([]string{c.file}, strings.Split(NormalizeWatchPaths(c.patterns), "\n")); got != c.want {
			t.Errorf("%q with %q: %v", c.patterns, c.file, got)
		}
	}
	if got := NormalizeWatchPaths(" /api/** \n\n! /docs/** "); got != "api/**\n!docs/**" {
		t.Errorf("normalized to %q", got)
	}
}

func TestSkipMarkers(t *testing.T) {
	for message, want := range map[string]bool{"[SKIP ci] refactor": true, "More detail [skip CD]": true, "skip cd": false} {
		if got := SkipsDeployAny(nil, message); got != want {
			t.Errorf("%q: %v", message, got)
		}
	}
}
