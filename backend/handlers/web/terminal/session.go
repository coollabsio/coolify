package terminal

import (
	"cmp"
	"errors"
	"net/http"
	"os"
	"time"

	"app/handlers/web/servers"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/websession"
)

const (
	tokenLifetime = time.Minute
	// The 8 hours limit of the terminal server plus a margin.
	sessionLifetime = 8*time.Hour + 10*time.Minute

	shellCommand = "PATH=$PATH:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin && " +
		"if [ -f ~/.profile ]; then . ~/.profile; fi && " +
		`if [ -n "$SHELL" ] && [ -x "$SHELL" ] && [ "${SHELL##*/}" != nologin ] && [ "${SHELL##*/}" != false ]; then exec $SHELL; ` +
		"elif command -v bash >/dev/null 2>&1; then exec bash; else sh; fi"
)

func tokenKey(token string) string { return "terminal-session:" + token }

func sessionKey(id string) string { return "terminal-live-session:" + id }

func denied(message string) error {
	return &webauth.Abort{Status: http.StatusForbidden, Message: message}
}

// mode is the terminal mode of a container: "attach" for docker attach, and "shell" for docker exec.
func mode(value string) string {
	if value == "attach" {
		return value
	}
	return "shell"
}

func nullable(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// newToken is TerminalSessionService::issue(). container is "" for a shell on the server.
func newToken(c *webauth.Context, cache remote.RedisCache, s *servers.Server, container, mode string) (string, error) {
	token := websession.Random(64)
	return token, cache.PutValue(c, tokenKey(token), apiwrite.M(
		"user_id", c.User.ID, "team_id", c.Team.ID, "server_uuid", s.UUID, "container", nullable(container), "mode", mode,
		"client_ip", c.ClientIP(), "user_agent", nullable(c.R.UserAgent())), tokenLifetime)
}

// take reads a token and deletes it, so that it works one time. It returns nil for an unknown token.
func take(c *webauth.Context, cache remote.RedisCache, token string) (*phpserialize.Value, error) {
	release, ok, err := cache.LockAs(c, tokenKey(token)+":lock", websession.Random(40), 5*time.Second)
	if err != nil || !ok {
		return nil, err
	}
	payload, err := cache.PullValue(c, tokenKey(token))
	return payload, errors.Join(err, release())
}

// Redeem is TerminalSessionService::redeem(): the terminal server exchanges a token for the SSH command.
func Redeem(c *webauth.Context) (*webauth.Response, error) {
	if err := validate(c, apiwrite.F("token", "required", "string", "size:64")); err != nil {
		return nil, err
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	payload, err := take(c, env.Cache, text(c, "token"))
	if err != nil {
		return nil, err
	}
	user, isUser := payload.Get("user_id").Integer()
	team, isTeam := payload.Get("team_id").Integer()
	uuid, isServer := payload.Get("server_uuid").Str()
	if !isUser || !isTeam || !isServer || user != c.User.ID || team != c.Team.ID || !has(payload, "container") {
		return nil, denied("Invalid or expired terminal token.")
	}
	s, err := servers.Find(c, uuid)
	if err != nil {
		return nil, err
	}
	allowed, err := open(c, s)
	if err != nil {
		return nil, err
	}
	var ownKey bool
	if err := c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM private_keys WHERE id=$1 AND team_id=$2)`, s.PrivateKeyID, c.Team.ID).Scan(&ownKey); err != nil {
		return nil, err
	}
	if !allowed || !ownKey {
		return nil, denied("Terminal target is not authorized.")
	}
	command, kind := shellCommand, "host"
	container, isContainer := payload.Get("container").Str()
	if payload.Get("container").Kind() != phpserialize.Null {
		if !isContainer || !containerName.Match(container) {
			return nil, denied("Terminal container is not authorized.")
		}
		status, err := proxy.ContainerStatus(c, c.App.Write.Remote, s.Server, container)
		if err != nil {
			return nil, err
		}
		if status != "running" {
			return nil, denied("Terminal container is not authorized.")
		}
		chosen, _ := payload.Get("mode").Str()
		kind = mode(chosen)
		command = containerCommand(s, container, kind)
	}
	ssh, err := c.App.Write.Remote.SessionCommand(c, s.Server.Server, command)
	if err != nil {
		return nil, err
	}
	id := websession.Random(64)
	live := phpserialize.From(apiwrite.M("user_id", c.User.ID, "team_id", s.TeamID, "server_uuid", s.UUID, "server_name", s.Name, "container", nullable(container), "mode", kind,
		"client_ip", payload.Get("client_ip"), "user_agent", payload.Get("user_agent"), "started_at", c.App.Now().Unix()))
	if err := env.Cache.PutValue(c, sessionKey(id), live, sessionLifetime); err != nil {
		return nil, err
	}
	if err := c.Write(func(u *apiwrite.Unit) error {
		return u.Audit("terminal.session.started", auditContext(live, "started"))
	}); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("command", ssh, "session_id", id))
}

// open tells whether terminals of the server are allowed at all, for any user.
func open(c *webauth.Context, s *servers.Server) (bool, error) {
	if !s.Is("is_terminal_enabled") || s.Is("force_disabled") || s.IsTransferredAway() {
		return false, nil
	}
	return subscribed(c, s.TeamID)
}

// subscribed is serverTeamHasSubscription(): on Cloud, the team pays or its subscription ends with the period.
func subscribed(c *webauth.Context, team int64) (paid bool, err error) {
	if !c.App.Write.Cloud || team == 0 {
		return true, nil
	}
	if os.Getenv("SUBSCRIPTION_PROVIDER") != "stripe" {
		return false, nil
	}
	err = c.App.DB.QueryRowContext(c, `SELECT COALESCE((SELECT stripe_invoice_paid OR stripe_cancel_at_period_end FROM subscriptions WHERE team_id=$1 ORDER BY id LIMIT 1),false)`, team).Scan(&paid)
	return paid, err
}

// Check is TerminalSessionService::check(). It uses the team of the server, not the session team, because the user can
// switch teams while the terminal runs.
func Check(c *webauth.Context) (*webauth.Response, error) {
	if err := validate(c, apiwrite.F("session_id", "required", "string", "size:64")); err != nil {
		return nil, err
	}
	env, err := webaction.Environment(c)
	if err != nil {
		return nil, err
	}
	live, err := env.Cache.GetValue(c, sessionKey(text(c, "session_id")))
	if err != nil {
		return nil, err
	}
	if user, ok := live.Get("user_id").Integer(); !ok || user != c.User.ID {
		return nil, denied("Terminal session is not active.")
	}
	refused := denied("Terminal session is no longer authorized.")
	id, _ := live.Get("team_id").Integer()
	uuid, _ := live.Get("server_uuid").Str()
	team := c.User.TeamByID(id)
	if team == nil || !team.Admin() || team.TwoFactorRequired && !c.User.TwoFactor {
		return nil, refused
	}
	s, err := servers.FindInTeam(c, id, uuid)
	if errors.As(err, new(*webauth.Abort)) {
		return nil, refused
	}
	if err != nil {
		return nil, err
	}
	if allowed, err := open(c, s); err != nil || !allowed {
		return nil, cmp.Or(err, refused)
	}
	return c.JSON(http.StatusOK, inertia.P("active", true))
}

// End is TerminalSessionService::end(). The terminal server reports the end of a shell, also after a logout: the secret
// session id authenticates it. An unknown session is ignored.
func End(c *webauth.Context) (*webauth.Response, error) {
	if err := validate(c, apiwrite.F("session_id", "required", "string", "size:64"),
		apiwrite.F("reason", "required", "string", "in:exited,disconnected,replaced,rejected,idle,max_duration,revoked")); err != nil {
		return nil, err
	}
	cache, err := c.App.Write.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("webterminal: no Redis cache")
	}
	live, err := redis.PullValue(c, sessionKey(text(c, "session_id")))
	if err != nil {
		return nil, err
	}
	if live == nil {
		return c.Empty(http.StatusNoContent), nil
	}
	user, _ := live.Get("user_id").Integer()
	started, _ := live.Get("started_at").Integer()
	context := auditContext(live, "ended")
	context.Set("reason", text(c, "reason"))
	context.Set("duration_seconds", max(0, c.App.Now().Unix()-started))
	err = c.App.Write.ActingAsUser(c.R, access.Principal{UserID: user}).InTx(c, func(u *apiwrite.Unit) error {
		return u.Audit("terminal.session.ended", context)
	})
	if err != nil {
		return nil, err
	}
	return c.Empty(http.StatusNoContent), nil
}

func has(value *phpserialize.Value, key string) bool {
	for _, item := range value.Items() {
		if item.Key.String() == key {
			return true
		}
	}
	return false
}

// auditContext is TerminalSessionService::auditContext(). The address and the browser are those of the page, because the
// terminal server sends these requests.
func auditContext(live *phpserialize.Value, action string) *apiwrite.Map {
	name, _ := live.Get("server_name").Str()
	target, isContainer := live.Get("container").Str()
	if !isContainer {
		target = "host"
	}
	return apiwrite.M("resource", "server", "team_id", plain(live, "team_id"), "user_id", plain(live, "user_id"), "server_uuid", plain(live, "server_uuid"),
		"server_name", name, "container", plain(live, "container"), "mode", plain(live, "mode"), "actor_ip", plain(live, "client_ip"),
		"actor_user_agent", plain(live, "user_agent"), "audit_description", "Terminal session "+action+" on "+name+" ("+target+")")
}

// plain gives a text or a number of the session, and nil for null.
func plain(live *phpserialize.Value, key string) any {
	if number, ok := live.Get(key).Integer(); ok {
		return number
	}
	if text, ok := live.Get(key).Str(); ok {
		return text
	}
	return nil
}
