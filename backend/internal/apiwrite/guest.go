package apiwrite

import (
	"crypto/sha256"
	"fmt"
	"log"
	"net/http"
	"time"
)

// HTML is the body of response($text), which Laravel sends as text/html.
type HTML string

// HandleGuest runs h for a request without a user, for example a webhook. Model
// writes then have no audit event, as in Auditable. The events of Audit have the
// address of the client, and the team of their application.
func (s *Service) HandleGuest(h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := &Call{Unit: s.unit(r.Context()), R: r, w: w}
		c.guest = &actor{R: r}
		s.reply(w, r, nil, c, h)
	}
}

// client is the actor whose address an audit event gets: a user or a guest.
func (u *Unit) client() *actor {
	if u.actor != nil {
		return u.actor
	}
	return u.guest
}

// WebhookFailure is auditLogWebhookFailure(). It keeps only the first failure for
// each client, reason and target in five minutes, together with PHP.
func (u *Unit) WebhookFailure(provider, reason string, context *Map) error {
	r := u.guest.R
	event := "webhook." + provider + ".signature_failed"
	ip, err := u.clientIP()
	if err != nil {
		return err
	}
	fingerprint, err := Encode([]any{event, String(ip), reason, context.Get("server_uuid"), context.Get("application_uuid"), context.Get("github_app_id"), "", nil, nil, nil, nil})
	if err != nil {
		return err
	}
	fresh, err := u.Effects.Redis.SetNX(u.Ctx, fmt.Sprintf("%saudit-failure-dedup:%x", u.Effects.Prefix, sha256.Sum256(fingerprint)), "b:1;", 5*time.Minute).Result()
	if err != nil {
		log.Print("cannot read the audit window of a webhook failure")
	} else if !fresh {
		return nil
	}
	var header any
	for _, name := range []string{"X-GitHub-Event", "X-Gitlab-Event", "X-Gitea-Event", "X-Forgejo-Event", "X-Event-Key"} {
		if values := r.Header.Values(name); len(values) > 0 {
			header = values[0]
			break
		}
	}
	all := M("reason", reason, "method", r.Method, "path", trimSlashes(r.URL.Path), "event_header", header)
	for _, key := range context.Keys() {
		all.Set(key, context.Get(key))
	}
	return u.Audit(event, all, "warning")
}

func trimSlashes(path string) string {
	for len(path) > 1 && path[0] == '/' {
		path = path[1:]
	}
	for len(path) > 1 && path[len(path)-1] == '/' {
		path = path[:len(path)-1]
	}
	return path
}

// contextTeam is AuditEvent::teamIdFromContext().
func (u *Unit) contextTeam(context *Map) (any, error) {
	uuid, _ := context.Get("application_uuid").(string)
	if uuid == "" {
		return nil, nil
	}
	apps, err := u.List("application", "id", "uuid=$1", uuid)
	if err != nil || len(apps) == 0 {
		return nil, err
	}
	team, found, err := u.team(apps[0])
	if err != nil || !found {
		return nil, err
	}
	return team, nil
}
