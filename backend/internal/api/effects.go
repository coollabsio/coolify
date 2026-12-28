package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/handoff"
)

// notifyFailure warns the team of a newly blocked token once a day, as ThrottleFailedApiRequests in PHP.
func (a *App) notifyFailure(r *http.Request, status int) {
	digest, id, ok := access.Bearer(r.Header.Get("Authorization"))
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	var token int64
	var team sql.NullInt64
	err := a.DB.QueryRowContext(ctx, `SELECT t.id, teams.id FROM personal_access_tokens t LEFT JOIN teams ON teams.id = t.team_id::bigint
		WHERE t.token = $1 AND ($2::bigint IS NULL OR t.id = $2) AND t.team_id::bigint <> 0 ORDER BY t.id LIMIT 1`, digest, id).Scan(&token, &team)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil {
		log.Print("cannot read the API token that sends failed requests")
		return
	}
	fresh, err := a.Effects.Redis.SetNX(ctx, a.Effects.Prefix+"api-token-failing-notified:"+strconv.FormatInt(token, 10), "b:1;", 24*time.Hour).Result()
	if err != nil {
		log.Print("cannot save the notification state of the API token")
		return
	}
	if !fresh || !team.Valid {
		return
	}
	if err := a.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\ApiTokenFailingNotification`, Args: handoff.Args{
		"notifiable": handoff.Model("Team", team.Int64), "token": handoff.Model("PersonalAccessToken", token), "failedRequests": a.Failed,
		"lastRequest": fmt.Sprintf("%s /%s → %d", r.Method, strings.Trim(r.URL.EscapedPath(), "/"), status)}}); err != nil {
		log.Print("cannot queue the notification of the API token")
	}
}

// LogAudit mirrors a stored event to the optional audit file, as auditLog() in PHP.
func (a *App) LogAudit(r *http.Request, id int64) {
	ctx := r.Context()
	var event, level, agent string
	var ip, email, tokenName, user, team, token any // Text, a number or NULL.
	var metadata []byte
	err := a.Effects.Writer.QueryRowContext(ctx, `SELECT event, level, COALESCE(user_agent,''), ip_address, actor_email, actor_token_name,
		actor_id, team_id, actor_token_id, COALESCE(metadata::text,'[]') FROM audit_events WHERE id=$1`, id).
		Scan(&event, &level, &agent, &ip, &email, &tokenName, &user, &team, &token, &metadata)
	if err != nil {
		log.Print("audit: cannot read the event for the audit file")
		return
	}
	if token != nil {
		team = fmt.Sprint(team) // PHP takes it from the token, where the column is text.
	}
	entry := apiwrite.M("event", event, "ip", ip, "ua", agent, "user_id", user, "user_email", email, "team_id", team,
		"token_id", token, "token_name", tokenName, "method", r.Method, "path", cmp.Or(strings.Trim(r.URL.EscapedPath(), "/"), "/"))
	if values, err := apiwrite.Decode(metadata); err == nil {
		if values, ok := values.(*apiwrite.Map); ok {
			for _, key := range values.Keys() {
				entry.Set(key, values.Get(key))
			}
		}
	}
	now := time.Now
	if a.Effects.Clock != nil {
		now = a.Effects.Clock
	}
	if err := a.AuditFile.Write(now(), level, event, apiwrite.Redact(entry).(*apiwrite.Map)); err != nil {
		log.Print("audit: cannot write the audit file")
	}
}
