package webauth

import (
	"fmt"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/identity"
	"app/internal/phpvalue"
	"app/internal/websession"
)

// NewPassword validates a new password as ['required', Password::defaults(), 'confirmed']. field names it in the messages.
func (c *Context) NewPassword(field string, value, confirmation any) []string {
	label := "The " + strings.ReplaceAll(field, "_", " ") + " field "
	if text, ok := value.(string); value == nil || ok && !phpvalue.Filled(text) {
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
	out = identity.WeakPassword(c, c.App.Write.HTTP, field, password, c.App.Env == "production" || c.App.Env == "testing")
	if again, ok := confirmation.(string); !ok || again != password {
		out = append(out, label+"confirmation does not match.")
	}
	return out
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
	hashed, err := identity.HashPassword(password)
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
	if err := c.SignOutEverywhere(c.User.ID); err != nil {
		return err
	}
	// PHP still has the user at the end of the request, so AuthenticateSession writes the hash into the new session.
	c.Session.Put(passwordKey, c.App.cookieHash(hashed))
	return nil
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
	if reset == "" || phpvalue.ScanInt(count) < 5 {
		return "", nil
	}
	return fmt.Sprintf("Too many attempts. Try again in %d seconds.", max(0, phpvalue.ScanInt(reset)-c.App.Now().Unix())), nil
}
