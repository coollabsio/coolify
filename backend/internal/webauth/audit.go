package webauth

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
)

// Audit writes auditLog($event, $context, $level). A failure must not stop the action, as in PHP.
func (c *Context) Audit(event, level string, context *apiwrite.Map) {
	if err := c.audit(event, level, context); err != nil {
		LogError("save audit event", err)
	}
}

func (c *Context) AuditLogin(event, level string, user *User) {
	var team, id, name, email any
	if user != nil {
		if current, ok := c.Session.TeamID(); ok && user.Membership(current) != nil {
			team = current
		}
		id, name, email = user.ID, user.Name, user.Email
	}
	c.Audit(event, level, apiwrite.M("team_id", team, "resource", "user", "user_name", name, "actor_id", id, "actor_name", name, "actor_email", email))
}

var emailAddress = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+/=?^_{|}~-]+(?:\.[A-Za-z0-9!#$%&'*+/=?^_{|}~-]+)*@(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func (c *Context) AuditFailedLogin(email string) {
	attempted := "[invalid]"
	if ValidEmail(email) {
		attempted = email
	}
	// One row for each address and email in a minute, shared with PHP.
	if !c.FirstFailure("audit-failure-dedup", []any{"auth.user.login_failed", c.ClientIP(), nil, nil, nil, nil, strings.ToLower(attempted), nil, nil, nil, nil}) {
		return
	}
	c.Audit("auth.user.login_failed", "warning", apiwrite.M("attempted_email", attempted, "guard", "web"))
}

func (c *Context) audit(event, level string, context *apiwrite.Map) error {
	parts := strings.Split(event, ".")
	resource, action := parts[1], parts[len(parts)-1]
	if value, ok := context.Get("resource").(string); ok {
		resource = value
	}
	actorType := "system"
	actor := map[string]any{"actor_id": nil, "actor_name": nil, "actor_email": nil}
	var team any
	if c.User != nil {
		if parts[0] != "system" {
			actorType = "user"
		}
		actor = map[string]any{"actor_id": c.User.ID, "actor_name": c.User.Name, "actor_email": c.User.Email}
	}
	if c.Team != nil {
		team = c.Team.ID
	}
	metadata := apiwrite.M()
	var uuid, name any
	for _, key := range context.Keys() {
		value := context.Get(key)
		if _, given := actor[key]; given {
			actor[key] = value
		}
		if key == "team_id" {
			team = value
		}
		if key == resource+"_uuid" || uuid == nil && strings.HasSuffix(key, "_uuid") {
			uuid = value
		}
		if key == resource+"_name" || name == nil && strings.HasSuffix(key, "_name") {
			name = apiwrite.Redact(value)
		}
		if key != "actor_email" {
			metadata.Set(key, value)
		}
	}
	title, _ := name.(string)
	if name == nil {
		title = apiwrite.Headline(resource)
	}
	encoded, err := apiwrite.Encode(apiwrite.Redact(metadata))
	if err != nil {
		return err
	}
	var ip, agent any
	if text := c.ClientIP(); text != "" {
		ip = text
	}
	if text := strings.ToValidUTF8(c.R.UserAgent(), "�"); text != "" {
		agent = text
	}
	_, err = c.App.DB.ExecContext(c, `INSERT INTO audit_events(team_id,event,source,action,level,actor_type,actor_id,actor_name,actor_email,
 resource_type,resource_uuid,resource_name,description,metadata,ip_address,user_agent,created_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::json,$15,left($16,200),$17::timestamp)`,
		team, event, parts[0], action, level, actorType, actor["actor_id"], actor["actor_name"], actor["actor_email"],
		resource, uuid, name, strings.TrimSpace(title+" "+apiwrite.Headline(action)), string(encoded), ip, agent, c.App.Timestamp())
	return err
}

// Timestamp formats the time for a column without a time zone, as Eloquent does.
func (a *App) Timestamp() string { return a.Now().UTC().Format(time.DateTime) }

// FirstFailure tells whether the same failure did not happen in the last minute, in both runtimes. Nothing limits the
// callback requests of a client without a login.
func (c *Context) FirstFailure(name string, fingerprint []any) bool {
	raw, err := apiwrite.Encode(fingerprint)
	if err != nil {
		return true
	}
	fresh, err := c.App.Redis.SetNX(c, fmt.Sprintf("%s%s:%x", c.App.CachePrefix, name, sha256.Sum256(raw)), "b:1;", time.Minute).Result()
	return err != nil || fresh
}

func ValidEmail(email string) bool {
	local, _, _ := strings.Cut(email, "@")
	return len(local) <= 64 && len(email) <= 254 && emailAddress.MatchString(email)
}
