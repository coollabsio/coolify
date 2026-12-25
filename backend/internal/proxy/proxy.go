package proxy

import (
	"cmp"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
)

// Types of a proxy that Coolify starts.
const (
	Traefik = "TRAEFIK"
	Caddy   = "CADDY"
)

const (
	container         = "coolify-proxy"
	rotationContainer = "coolify-proxy-logrotate"
	restartMode       = "unless-stopped"
	noFailure         = " 2>/dev/null || true"
)

// BasePath is base_configuration_dir().
func BasePath() string { return cmp.Or(os.Getenv("BASE_CONFIG_PATH"), "/data/coolify") }

// Proxy is the proxy of one server inside a unit of work. The server record is the model that PHP keeps in memory,
// so its proxy attributes can be older than the row.
type Proxy struct {
	U      *apiwrite.Unit
	Server *apiwrite.Record
	State  *serverstate.Server // The settings and the SSH connection.

	Activity int64 // The activity of the last Start or Restart, or 0.
}

// Open reads the state of a loaded server.
func Open(u *apiwrite.Unit, server *apiwrite.Record) (*Proxy, error) {
	state, err := serverstate.Load(u.Ctx, u.Tx, server.ID())
	return &Proxy{U: u, Server: server, State: state}, err
}

// Path is proxyPath().
func Path(kind string) string {
	switch kind {
	case Traefik:
		return BasePath() + "/proxy/"
	case Caddy:
		return BasePath() + "/proxy/caddy"
	case "NGINX":
		return BasePath() + "/proxy/nginx"
	}
	return BasePath() + "/proxy"
}

func (p *Proxy) get(name string) any     { return apiwrite.ServerProxy(p.Server).Get(name) }
func (p *Proxy) text(name string) string { return apiwrite.String(p.get(name)) }
func (p *Proxy) kind() string            { return p.text("type") }
func (p *Proxy) path() string            { return Path(p.kind()) }
func (p *Proxy) hostPath() string        { return dockerconf.DevHostPath(p.Server.Text("ip"), p.path()) }

// save sets proxy attributes, as name and value, and saves the server.
func (p *Proxy) save(pairs ...any) error {
	attributes := apiwrite.ServerProxy(p.Server)
	for i := 0; i < len(pairs); i += 2 {
		attributes.Set(pairs[i].(string), pairs[i+1])
	}
	if err := p.Server.Set("proxy", attributes); err != nil {
		return err
	}
	return p.U.Save(p.Server)
}

// run commits first, so no transaction stays open during SSH.
func (p *Proxy) run(ignoreErrors bool, commands ...string) (remote.Output, error) {
	if err := p.U.Commit(); err != nil {
		return remote.Output{}, err
	}
	return p.U.Remote.Run(p.U.Ctx, p.State.Server, commands, remote.Opts{IgnoreErrors: ignoreErrors})
}

func (p *Proxy) updated(activity any) {
	args := handoff.Args{"teamId": p.Server.Raw("team_id")}
	if activity != nil {
		args["activityId"] = activity
	}
	p.U.Dispatch(handoff.Job{Class: `App\Events\ProxyStatusChangedUI`, Args: args})
}

// MarkApplied is markProxyConfigurationApplied().
func (p *Proxy) MarkApplied(configuration string) error {
	hash := Hash(configuration)
	if err := p.save("last_applied_settings", hash, "certificates_restart_required", false); err != nil {
		return err
	}
	versions, err := p.U.List("proxy_configuration_version", "id DESC", "server_id=$1 AND hash=$2", p.Server.ID(), hash)
	if err != nil || len(versions) == 0 {
		return err
	}
	if err := versions[0].Set("applied_at", p.U.Now()); err != nil {
		return err
	}
	return p.U.Save(versions[0])
}

// Hash is ProxyConfigurationVersion::hashOf().
func Hash(configuration string) string { return sum(encode(configuration)) }

func encode(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

func sum(text string) string {
	hash := md5.Sum([]byte(text))
	return hex.EncodeToString(hash[:])
}

// empty is empty(trim($text)).
func empty(text string) bool {
	text = strings.Trim(text, " \t\n\r\x00\x0b")
	return text == "" || text == "0"
}

func transitionKey(uuid string) string { return "proxy-transition:" + uuid }
func dashboardKey(id int64) string {
	return "server:" + apiwrite.String(id) + ":traefik:dashboard_available"
}

// Running is RefreshDefaultRedirectJob::proxyIsStillRunning().
func Running(ctx context.Context, env *serverstate.Env, server *serverstate.Server) (bool, error) {
	kind := server.ProxyType()
	if server.Proxy.Get("status") != "running" || apiwrite.Bool(server.Proxy.Get("force_stop")) || kind != Traefik && kind != Caddy {
		return false, nil
	}
	changing, err := env.ProxyTransition(ctx, server)
	return !changing, err
}

// ReleaseRefresh is releaseDefaultRedirectRefresh().
func ReleaseRefresh(ctx context.Context, env *serverstate.Env, server *serverstate.Server, hash string) error {
	return env.Cache.Forget(ctx, "default-redirect-refresh:"+server.UUID+":"+hash)
}

// Refusal is an exception of PHP with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

const errNoConfiguration = Refusal("Could not get or generate proxy configuration")

const transition = 5 * time.Minute
