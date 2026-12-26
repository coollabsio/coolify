package main

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"app/handlers/api/projects"
	"app/handlers/api/servers"
	"app/handlers/api/system"
	"app/handlers/api/teams"
	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/auditlog"
	"app/internal/handoff"
	"app/internal/mcp"
	"go.laravel.com/crypt"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

type api struct {
	write                            *apiwrite.Service
	queue                            *handoff.Queue
	apiWrites, webhooks, mcpServer   bool
	mcp                              *mcp.Server
	effects                          *access.Effects
	auditFile                        *auditlog.File
	root                             string
	db                               *sql.DB
	version                          string
	migrations                       []string
	enabled, cloud, writes, extended bool
	rate, failed                     int
	limits                           limits
}

func (a *api) router() (*routing.Router, error) {
	routes := routing.New()
	routes.Handle("GET /api/health", http.HandlerFunc(a.health))
	routes.Handle("GET /api/v1/health", http.HandlerFunc(a.health))
	routes.Handle("GET /api/v1/version", a.protected(func(w http.ResponseWriter, r *http.Request, _ access.Principal) {
		system.Version(w, a.version)
	}))
	project := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Serve(w, r, a.db, p, r.PathValue("uuid"))
	})
	routes.Handle("GET /api/v1/projects", project)
	routes.Handle("GET /api/v1/projects/{uuid}", project)
	routes.Handle("GET /api/v1/projects/{uuid}/environments", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Environments(w, r, a.db, p, r.PathValue("uuid"))
	}))
	routes.Handle("GET /api/v1/servers/{uuid}/resources", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		servers.Resources(w, r, a.db, p, r.PathValue("uuid"))
	}))
	team := a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		teams.Show(w, r, a.db, p)
	})
	for _, path := range []string{"tags", "teams", "teams/current", "team"} {
		routes.Handle("GET /api/v1/"+path, team)
	}
	if a.extended {
		a.registerControls(routes)
		a.registerApps(routes)
		a.registerAudit(routes)
		a.registerBackups(routes)
		a.registerConfigLinks(routes)
		a.registerCredentials(routes)
		a.registerDatabases(routes)
		a.registerDeploys(routes)
		a.registerDestinations(routes)
		a.registerDNS(routes)
		a.registerEnvironment(routes)
		a.registerEnvs(routes)
		a.registerExport(routes)
		a.registerKeys(routes)
		a.registerMetrics(routes)
		a.registerNotifications(routes)
		a.registerProviders(routes)
		a.registerResources(routes)
		a.registerServers(routes)
		a.registerServices(routes)
		a.registerTasks(routes)
		a.registerTeams(routes)
		a.registerTransfer(routes)
		a.registerVulnerabilities(routes)
		a.registerWorkers(routes)
	}
	if a.writes && a.effects != nil {
		// Coolify fixes the cipher in config/app.php. Only new audit rows are
		// encrypted here, so the writer needs only the current application key.
		audit, err := crypt.New(os.Getenv("APP_KEY"), crypt.AES256CBC)
		if err != nil {
			return nil, errors.New("project writes require a valid AES-256-CBC APP_KEY")
		}
		if a.extended {
			a.registerProjectCRUD(routes, audit)
		}
		routes.Handle("PATCH /api/v1/projects/{uuid}", a.protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
			projects.Patch(w, r, a.db, a.effects, p, r.PathValue("uuid"), a.cloud, audit)
		}))
	}
	if a.effects != nil && (a.apiWrites && a.extended || a.webhooks) {
		if err := a.enableWrites(); err != nil {
			return nil, err
		}
		if a.apiWrites && a.extended {
			a.registerWriteAreas(routes)
		}
		if a.webhooks {
			a.registerWebhooks(routes)
		}
		if a.mcpServer {
			a.registerMCP(routes)
		}
	}
	return routes, nil
}

func (a *api) routes() (http.Handler, error) {
	routes, err := a.router()
	if err != nil {
		return nil, err
	}
	return a.kernel(routes)
}

func (a *api) kernel(routes *routing.Router) (http.Handler, error) {
	handler, err := routes.Handler()
	if err != nil {
		return nil, err
	}
	// access.ClientIP decides which proxy may name the client. Without this, the kernel removes the forwarded headers first.
	proxies, err := web.ParseProxies("*")
	if err != nil {
		return nil, err
	}
	kernel := &web.Kernel{Handler: handler, Proxies: proxies}
	if a.mcp != nil {
		a.mcp.API = kernel
	}
	return kernel, nil
}

func (a *api) client(r *http.Request) string {
	var proxies string
	if a.db != nil {
		// Health must still work while the instance settings table is being migrated.
		_ = a.db.QueryRowContext(r.Context(), "SELECT COALESCE(trusted_proxies,'') FROM instance_settings WHERE id=0").Scan(&proxies)
	}
	return "ip:" + access.ClientIP(r, proxies, a.cloud).String()
}

func (a *api) health(w http.ResponseWriter, r *http.Request) {
	limit := a.rate
	if r.URL.Path == "/api/health" {
		limit = 1000
	}
	if a.limits.allow(r.Context(), w, a.client(r), limit, time.Now().Unix()) {
		system.Health(w, r, a.db, a.enabled, a.migrations)
	}
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

func (a *api) protected(next func(http.ResponseWriter, *http.Request, access.Principal)) http.HandlerFunc {
	return a.throttled(nil, next)
}

// throttled is protected() with one more limit. PHP applies every limit before it
// checks the membership and the abilities, so a refused request also counts.
func (a *api) throttled(limit func(http.ResponseWriter, *http.Request, access.Principal) bool, next func(http.ResponseWriter, *http.Request, access.Principal)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if access.BridgeOf(r.Context()) != nil {
			allow := func(access.Principal) bool { return true }
			if p, ok := access.Authenticate(w, r, a.db, a.cloud, allow, a.effects); ok {
				next(w, r, p)
			}
			return
		}
		a.countFailures(w, r, func(response *statusWriter, now int64) {
			p, ok := access.Authenticate(response, r, a.db, a.cloud, func(p access.Principal) bool {
				return a.allowUser(response, r, p, now) && (limit == nil || limit(response, r, p))
			}, a.effects)
			if ok {
				next(response, r, p)
			}
		})
	}
}

func (a *api) allowUser(w http.ResponseWriter, r *http.Request, p access.Principal, now int64) bool {
	client := "user:" + strconv.FormatInt(p.UserID, 10)
	if p.UserID == 0 {
		client = a.client(r)
	}
	return a.limits.allow(r.Context(), w, client, a.rate, now)
}

// countFailures blocks a client after too many refused requests.
func (a *api) countFailures(w http.ResponseWriter, r *http.Request, serve func(*statusWriter, int64)) {
	now := time.Now().Unix()
	key := ""
	header := r.Header.Get("Authorization")
	if scheme, token, ok := strings.Cut(header, " "); ok && strings.EqualFold(scheme, "Bearer") && token != "" {
		key = fmt.Sprintf("token:%x", sha256.Sum256([]byte(token)))
	} else {
		key = a.client(r)
	}
	if a.failed > 0 && a.limits.checkBlock(r.Context(), w, key, now) {
		return
	}
	response := &statusWriter{w, http.StatusOK}
	defer func() {
		if a.limits.record(r.Context(), key, response.code, a.failed, now) && a.effects != nil {
			a.notifyFailure(r, response.code)
		}
	}()
	serve(response, now)
}
