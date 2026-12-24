package webauth

import (
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/outbound"
	"app/internal/websession"
)

var (
	mixedCase  = regexp.MustCompile(`\p{Ll}.*\p{Lu}|\p{Lu}.*\p{Ll}`)
	anyLetter  = regexp.MustCompile(`\pL`)
	anySymbol  = regexp.MustCompile(`\p{Z}|\p{S}|\p{P}`)
	anyNumeral = regexp.MustCompile(`\pN`)
)

// NewPassword validates a new password as ['required', Password::defaults(), 'confirmed']. field names it in the messages.
func (c *Context) NewPassword(field string, value, confirmation any) []string {
	label := "The " + strings.ReplaceAll(field, "_", " ") + " field "
	if text, ok := value.(string); value == nil || ok && websession.Trim(text) == "" {
		return []string{label + "is required."}
	}
	var out []string
	password, ok := value.(string)
	if !ok {
		out = append(out, label+"must be a string.")
		list, _ := value.([]any)
		fields, _ := value.(map[string]any)
		if len(list)+len(fields) < 8 {
			out = append(out, label+"must be at least 8 characters.")
		}
		return append(out, label+"confirmation does not match.")
	}
	if utf8.RuneCountInString(password) < 8 {
		out = append(out, label+"must be at least 8 characters.")
	}
	strict := c.App.Env == "production" || c.App.Env == "testing"
	for _, rule := range []struct {
		pattern *regexp.Regexp
		message string
		applies bool
	}{{mixedCase, "one uppercase and one lowercase letter", strict}, {anyLetter, "one letter", true}, {anySymbol, "one symbol", strict}, {anyNumeral, "one number", strict}} {
		if rule.applies && !rule.pattern.MatchString(password) {
			out = append(out, label+"must contain at least "+rule.message+".")
		}
	}
	if len(out) == 0 && strict && c.leaked(password) {
		out = append(out, "The given "+strings.ReplaceAll(field, "_", " ")+" has appeared in a data leak. Please choose a different "+strings.ReplaceAll(field, "_", " ")+".")
	}
	if again, ok := confirmation.(string); !ok || again != password {
		out = append(out, label+"confirmation does not match.")
	}
	return out
}

// leaked asks Have I Been Pwned with the first five digits of the hash. An error accepts the password, as in Laravel.
func (c *Context) leaked(password string) bool {
	sum := sha1.Sum([]byte(password))
	digest := strings.ToUpper(hex.EncodeToString(sum[:]))
	response, err := c.App.Write.HTTP.Do(c, outbound.Request{Method: http.MethodGet, URL: "https://api.pwnedpasswords.com/range/" + digest[:5],
		Header: map[string]string{"Add-Padding": "1"}, Timeout: 30 * time.Second})
	if err != nil {
		logError("check a password for leaks", err)
		return false
	}
	if response.Status < 200 || response.Status >= 300 {
		return false
	}
	for line := range strings.SplitSeq(string(response.Body), "\n") {
		if suffix, count, found := strings.Cut(strings.TrimSpace(line), ":"); found && suffix == digest[5:] && strings.Trim(count, "0") != "" {
			return true
		}
	}
	return false
}
