package phpvalue

import "strings"

var html = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")

// EscapeHTML is e().
func EscapeHTML(text string) string { return html.Replace(strings.ToValidUTF8(text, "\uFFFD")) }
