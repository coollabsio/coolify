package phpvalue

import "regexp"

// \v is in \s of PHP, but not in \s of Go. A password can have an @.
var gitURLCredentials = regexp.MustCompile(`(?i)^(https?://)[^/?#\s\v]*@`)

// GitURLWithoutCredentials is gitUrlWithoutCredentials(): an http(s) address without its user and password.
func GitURLWithoutCredentials(url string) string {
	return gitURLCredentials.ReplaceAllString(url, "$1")
}
