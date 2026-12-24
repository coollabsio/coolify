package imagescan

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/apivulnerabilities"
	"app/internal/phpvalue"
)

// With the u flag, \s of PCRE also matches the Unicode spaces.
const space = `[\s\v\x{85}\p{Z}]`

var (
	invisible    = regexp.MustCompile(`[\p{Cc}\p{Cf}]`)
	spaces       = regexp.MustCompile(space + `+`)
	markdownLink = regexp.MustCompile(`!?\[([^\]]*)\]\([^) ]*\)`)
	urlInParens  = regexp.MustCompile(`(?i)\( *(?:https?|ftp)://[^ ()]* *\)`)
	anyURL       = regexp.MustCompile(`(?i)(?:https?|ftp)://[^ ]+|www\.[^ ]+`)
	code         = regexp.MustCompile("`([^` ][^`]*[^` ]|[^` ]|)`")
	heading      = regexp.MustCompile(`^(?:#{1,6}|>) +`)
)

// clean removes control and format characters and cuts the text.
func clean(text string, limit int) string {
	runes := []rune(invisible.ReplaceAllString(text, ""))
	return string(runes[:min(len(runes), limit)])
}

func looksLikeChangelog(text string) bool {
	start := strings.TrimLeft(text, " \t\n\r\x00\v")
	return strings.HasPrefix(start, "[") || strings.HasPrefix(start, "- ") || strings.Contains(text, "Orabug") || strings.Contains(text, "Resolves:")
}

// title is ScannerText::title(): the first sentence of a description, else of the related one.
func title(own, related, pkg, version, severity string) string {
	text := ""
	if !looksLikeChangelog(own) {
		text = sentence(own)
	}
	if text == "" || text == "0" {
		if text = sentence(related); text == "" || text == "0" {
			text = sentence(own)
		}
	}
	if len(strings.Fields(text)) < 4 {
		return apivulnerabilities.FallbackTitle(pkg, version, severity)
	}
	return text
}

func isWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsNumber(r) || unicode.Is(unicode.M, r)
}

func wordBefore(text string, i int) bool {
	r, _ := utf8.DecodeLastRuneInString(text[:i])
	return i > 0 && isWord(r)
}

func wordAfter(text string, i int) bool {
	r, _ := utf8.DecodeRuneInString(text[i:])
	return i < len(text) && isWord(r)
}

// unwrap removes a pair of Markdown marks around a text that does not start or end with a space.
func unwrap(text string, marks []string, accept func(inner string) bool) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		end := -1
		var mark string
		for _, mark = range marks {
			if !strings.HasPrefix(text[i:], mark) || wordBefore(text, i) {
				continue
			}
			start := i + len(mark)
			for at := start + 1; at <= len(text)-len(mark); at++ {
				inner := text[start:at]
				if inner[0] != ' ' && text[at-1] != ' ' && strings.HasPrefix(text[at:], mark) && !wordAfter(text, at+len(mark)) && accept(inner) {
					end = at
					break
				}
			}
			if end >= 0 {
				break
			}
		}
		if end >= 0 {
			out.WriteString(text[i+len(mark) : end])
			i = end + len(mark)
			continue
		}
		out.WriteByte(text[i])
		i++
	}
	return out.String()
}

// removeURLs keeps the punctuation after a URL.
func removeURLs(text string) string {
	var out strings.Builder
	for from := 0; ; {
		m := anyURL.FindStringIndex(text[from:])
		if m == nil {
			return out.String() + text[from:]
		}
		start, end := from+m[0], from+m[1]
		if (text[start] == 'w' || text[start] == 'W') && wordBefore(text, start) {
			out.WriteString(text[from : start+1])
			from = start + 1
			continue
		}
		out.WriteString(text[from:start])
		out.WriteString(text[start+len(strings.TrimRight(text[start:end], ".,;:)")) : end])
		from = end
	}
}

// firstSentence cuts the text before a space and an upper-case letter, but not after "e.g." and "i.e.".
func firstSentence(text string) string {
	for i := range len(text) {
		if !strings.ContainsRune(".!?", rune(text[i])) || i+1 >= len(text) || text[i+1] != ' ' {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(strings.TrimLeft(text[i+1:], " ")); !unicode.IsUpper(next) {
			continue
		}
		if i >= 3 {
			if before := strings.ToLower(text[i-3 : i]); (before == "e.g" || before == "i.e") && !wordBefore(text, i-3) {
				continue
			}
		}
		return text[:i+1]
	}
	return text
}

func sentence(text string) string {
	text = clean(spaces.ReplaceAllString(text, " "), 2000)
	text = markdownLink.ReplaceAllString(text, "$1")
	text = removeURLs(urlInParens.ReplaceAllString(text, ""))
	text = unwrap(text, []string{"**", "~~"}, func(string) bool { return true })
	text = unwrap(text, []string{"__"}, func(inner string) bool { return !strings.Contains(inner, "_") && strings.Contains(inner, " ") })
	text = heading.ReplaceAllString(code.ReplaceAllString(text, "$1"), "")
	text = firstSentence(apivulnerabilities.TidyTitle(phpvalue.Trim(spaces.ReplaceAllString(text, " "))))
	runes := []rune(text)
	if len(runes) <= 120 {
		return text
	}
	cut := string(runes[:119])
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " \t,;:.-") + "…"
}
