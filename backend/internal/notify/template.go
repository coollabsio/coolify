package notify

import (
	"strings"

	"app/internal/markdown"
)

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")

// e is e() of Blade.
func e(value string) string { return htmlEscaper.Replace(value) }

// layout is the component <x-emails.layout>. slot is Markdown with escaped values.
func layout(slot string) string {
	return "Hello,\n" + markdown.Render(strings.Trim(slot, " \t\n\r\x00\x0B")) + "\n" + markdown.Render("---") + "\n\nThank you,<br>\n" + e(AppName()) +
		"\n\n" + markdown.Render("[Contact Support](https://coolify.io/docs/contact)") + "\n"
}

// mailChannelDisabled is emails.notification-channel-disabled.
func mailChannelDisabled(channel, reason, url string) string {
	channel = e(channel)
	return layout("Coolify could not send " + channel + " notifications for your team 3 times in a row, so we disabled " + channel + " notifications.\n\n" +
		"Reason: " + e(reason) + "\n\nPlease fix the settings and enable " + channel + " notifications again [here](" + e(url) + ").")
}
