package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/auditlog"
	"app/internal/handoff"
	"github.com/redis/go-redis/v9"
)

// Keep request queries on the read-only pool. Project writes require a separate opt-in.
func (a *api) enableEffects(root string) error {
	options, err := redis.ParseURL(os.Getenv("COOLIFY_CACHE_URL"))
	if err != nil {
		return errors.New("COOLIFY_API_EFFECTS requires a valid COOLIFY_CACHE_URL for the Laravel cache database")
	}
	prefix, cache := os.Getenv("REDIS_PREFIX"), os.Getenv("CACHE_PREFIX")
	if prefix == "" || cache == "" {
		return errors.New("set REDIS_PREFIX and CACHE_PREFIX to the PHP cache prefixes")
	}
	if _, err := os.Stat(filepath.Join(root, "storage")); err != nil {
		return errors.New("COOLIFY_ROOT must contain the storage directory of the PHP application")
	}
	file, err := auditlog.FromEnv(root, a.cloud)
	if err != nil {
		return err
	}
	writer, err := openDB(os.Getenv("DATABASE_URL"), false)
	if err != nil {
		return err
	}
	client := redis.NewClient(options)
	a.root, a.auditFile = root, file
	a.effects = &access.Effects{Writer: writer, Redis: client, Prefix: prefix + cache, LogAudit: a.logAudit}
	a.limits.client = client
	a.limits.prefix = a.effects.Prefix
	return nil
}

// notifyFailure warns the team of a newly blocked token once a day, as NotifyFailingApiToken in PHP.
func (a *api) notifyFailure(r *http.Request, status int) {
	digest, id, ok := access.Bearer(r.Header.Get("Authorization"))
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	var token int64
	var team sql.NullInt64
	err := a.db.QueryRowContext(ctx, `SELECT t.id, teams.id FROM personal_access_tokens t LEFT JOIN teams ON teams.id = t.team_id::bigint
		WHERE t.token = $1 AND ($2::bigint IS NULL OR t.id = $2) AND t.team_id::bigint <> 0 ORDER BY t.id LIMIT 1`, digest, id).Scan(&token, &team)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil {
		log.Print("cannot read the API token that sends failed requests")
		return
	}
	fresh, err := a.effects.Redis.SetNX(ctx, a.effects.Prefix+"api-token-failing-notified:"+strconv.FormatInt(token, 10), "b:1;", 24*time.Hour).Result()
	if err != nil {
		log.Print("cannot save the notification state of the API token")
		return
	}
	if !fresh || !team.Valid {
		return
	}
	if err := a.queue.Push(ctx, handoff.Job{Class: `App\Notifications\ApiTokenFailingNotification`, Args: handoff.Args{
		"notifiable": handoff.Model("Team", team.Int64), "token": handoff.Model("PersonalAccessToken", token), "failedRequests": a.failed,
		"lastRequest": fmt.Sprintf("%s /%s → %d", r.Method, strings.Trim(r.URL.EscapedPath(), "/"), status)}}); err != nil {
		log.Print("cannot queue the notification of the API token")
	}
}

// logAudit mirrors a stored event to the optional audit file, as auditLog() in PHP.
func (a *api) logAudit(r *http.Request, id int64) {
	ctx := r.Context()
	var event, level, agent string
	var ip, email, tokenName, user, team, token any // Text, a number or NULL.
	var metadata []byte
	err := a.effects.Writer.QueryRowContext(ctx, `SELECT event, level, COALESCE(user_agent,''), ip_address, actor_email, actor_token_name,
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
	if a.effects.Clock != nil {
		now = a.effects.Clock
	}
	if err := a.auditFile.Write(now(), level, event, apiwrite.Redact(entry).(*apiwrite.Map)); err != nil {
		log.Print("audit: cannot write the audit file")
	}
}
