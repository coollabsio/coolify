package php

import (
	_ "embed"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// ascii.txt has one line per character that Str::ascii('en') replaces: the
// code point in hex, a tab and the replacement.
//
//go:embed ascii.txt
var asciiTable string

var asciiReplacements = sync.OnceValue(func() map[rune]string {
	table := make(map[rune]string, 1200)
	for line := range strings.Lines(asciiTable) {
		code, text, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if r, err := strconv.ParseInt(code, 16, 32); err == nil {
			table[rune(r)] = text
		}
	}
	return table
})

func ascii(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r == '\v' || r == '\f' {
			continue // Str::ascii() keeps only the tab and the line ends of the control characters.
		}
		if r < unicode.MaxASCII+1 {
			b.WriteRune(r)
		} else {
			b.WriteString(asciiReplacements()[r])
		}
	}
	return b.String()
}

var (
	underscores   = regexp.MustCompile(`_+`)
	notSlug       = regexp.MustCompile(`[^-\pL\pN\s\v]+`)
	slugSeparator = regexp.MustCompile(`[-\s\v]+`)
)

// Slug is Str::slug() with "-" as separator.
func Slug(text string) string {
	text = underscores.ReplaceAllString(ascii(text), "-")
	text = strings.ToLower(strings.ReplaceAll(text, "@", "-at-"))
	return strings.Trim(slugSeparator.ReplaceAllString(notSlug.ReplaceAllString(text, ""), "-"), "-")
}
