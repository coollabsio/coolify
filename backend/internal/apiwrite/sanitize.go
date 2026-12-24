package apiwrite

// Sanitize is sanitize_string() for a value that is not null.
func Sanitize(value string) string { return String(sanitize(value)) }
