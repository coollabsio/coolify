package webauth

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/apiwrite"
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
	out = WeakPassword(c, c.App.Write.HTTP, field, password, c.App.Env == "production" || c.App.Env == "testing")
	if again, ok := confirmation.(string); !ok || again != password {
		out = append(out, label+"confirmation does not match.")
	}
	return out
}

// WeakPassword is Password::min(8)->letters(), and with strict also ->mixedCase()->numbers()->symbols()->uncompromised().
func WeakPassword(ctx context.Context, client *outbound.Client, field, password string, strict bool) (out []string) {
	label := "The " + strings.ReplaceAll(field, "_", " ") + " field "
	if utf8.RuneCountInString(password) < 8 {
		out = append(out, label+"must be at least 8 characters.")
	}
	for _, rule := range []struct {
		pattern *regexp.Regexp
		message string
		applies bool
	}{{mixedCase, "one uppercase and one lowercase letter", strict}, {anyLetter, "one letter", true}, {anySymbol, "one symbol", strict}, {anyNumeral, "one number", strict}} {
		if rule.applies && !rule.pattern.MatchString(password) {
			out = append(out, label+"must contain at least "+rule.message+".")
		}
	}
	if len(out) == 0 && strict && leaked(ctx, client, password) {
		out = append(out, "The given "+strings.ReplaceAll(field, "_", " ")+" has appeared in a data leak. Please choose a different "+strings.ReplaceAll(field, "_", " ")+".")
	}
	return out
}

// leaked asks Have I Been Pwned with the first five digits of the hash. An error accepts the password, as in Laravel.
func leaked(ctx context.Context, client *outbound.Client, password string) bool {
	sum := sha1.Sum([]byte(password))
	digest := strings.ToUpper(hex.EncodeToString(sum[:]))
	response, err := client.Do(ctx, outbound.Request{Method: http.MethodGet, URL: "https://api.pwnedpasswords.com/range/" + digest[:5],
		Header: map[string]string{"Add-Padding": "1"}, Timeout: 30 * time.Second})
	if err != nil {
		LogError("check a password for leaks", err)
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

func FieldMessages(field string, messages []string) *Invalid {
	out := &Invalid{}
	for _, message := range messages {
		out.Errors = append(out.Errors, websession.FieldError{Field: field, Message: message})
	}
	return out
}

// ChangePassword saves the new password of the signed-in user and ends all of the sessions, also this one. reason goes to
// the audit log when it is not empty.
func (c *Context) ChangePassword(password, reason string) error {
	hashed, err := HashPasswordTemp(password)
	if err != nil {
		return err
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET password=$2,force_password_reset=CASE WHEN $3 THEN false ELSE force_password_reset END,updated_at=$4 WHERE id=$1`,
		c.User.ID, hashed, reason == "forced_reset", c.App.Timestamp()); err != nil {
		return err
	}
	var team any
	if c.Team != nil {
		team = c.Team.ID
	}
	context := apiwrite.M("team_id", team, "resource", "user", "user_name", c.User.Name)
	if reason != "" {
		context.Set("reason", reason)
	}
	c.Audit("ui.user.password_changed", "info", context)
	return c.SignOutEverywhere(c.User.ID)
}

// CurrentPasswordWait is currentUserPasswordThrottleMessage(): it does not count an attempt.
func (c *Context) CurrentPasswordWait() (string, error) {
	key := c.App.CachePrefix + "current-password:" + strconv.FormatInt(c.User.ID, 10)
	values, err := c.App.Redis.MGet(c, key, key+":timer").Result()
	if err != nil {
		return "", err
	}
	count, _ := values[0].(string)
	reset, _ := values[1].(string)
	if reset == "" || Atoi(count) < 5 {
		return "", nil
	}
	return fmt.Sprintf("Too many attempts. Try again in %d seconds.", max(0, Atoi(reset)-c.App.Now().Unix())), nil
}
