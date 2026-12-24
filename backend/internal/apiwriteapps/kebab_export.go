package apiwriteapps

import "strings"

// Kebab is Str::kebab().
func Kebab(text string) string {
	if text != "" && strings.Trim(text, "abcdefghijklmnopqrstuvwxyz") == "" {
		return text
	}
	return kebab(text)
}
