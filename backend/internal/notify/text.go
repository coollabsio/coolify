package notify

import (
	"regexp"
	"strings"

	"golang.org/x/text/width"
)

// The escapes of App\Notifications\ImageScan\NotificationText.
var (
	controlText  = regexp.MustCompile(`[\p{Cc}\p{Cf}]+`)
	markdownText = regexp.MustCompile("([\\\\`*_{}\\[\\]()#+\\-.!|~=])")
	discordText  = regexp.MustCompile("([\\\\*_~`|>\\[\\]()#])")
)

func plainText(value string) string { return trim(controlText.ReplaceAllString(value, " ")) }

func discordEscape(value string) string {
	return discordText.ReplaceAllString(plainText(value), `\$1`)
}

func slackEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(plainText(value))
}

func htmlEscape(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;").Replace(plainText(value))
}

func escapeMarkdown(value string) string { return markdownText.ReplaceAllString(value, `\$1`) }

func markdownEscape(value string) string { return escapeMarkdown(plainText(value)) }

// clip keeps the first characters, like mb_substr($value, 0, $length).
func clip(value string, length int) string {
	runes := []rune(value)
	return string(runes[:min(length, len(runes))])
}

// limit is Str::limit(). A wide character takes two columns.
func limit(text string, columns int) string {
	used := 0
	for i, char := range text {
		switch width.LookupRune(char).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			used++
		}
		if used++; used > columns {
			return strings.TrimRight(text[:i], " \n\r\t\v\x00") + "..."
		}
	}
	return text
}
