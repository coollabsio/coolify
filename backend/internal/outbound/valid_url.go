package outbound

// ValidURL is filter_var($url, FILTER_VALIDATE_URL).
func ValidURL(url string) bool {
	_, ok := parseURL(url)
	return ok
}
