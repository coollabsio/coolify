package servertransfer

// Linkable is isLinkableUrl(): a page may show the URL, which the other instance chooses, as a link.
func Linkable(value any) bool { return linkable(value) }
