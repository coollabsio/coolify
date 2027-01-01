package notify

import (
	"regexp"
	"strings"

	"app/internal/phpvalue"
)

// The escapes of App\Notifications\ImageScan\NotificationText.
var (
	controlText  = regexp.MustCompile(`[\p{Cc}\p{Cf}]+`)
	markdownText = regexp.MustCompile("([\\\\`*_{}\\[\\]()#+\\-.!|~=])")
	discordText  = regexp.MustCompile("([\\\\*_~`|>\\[\\]()#])")
)

func plainText(value string) string { return phpvalue.Trim(controlText.ReplaceAllString(value, " ")) }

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
