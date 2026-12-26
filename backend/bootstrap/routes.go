package bootstrap

import (
	"errors"
	"net/http"
	"os"

	"app/handlers/api/projects"
	"app/handlers/api/servers"
	"app/handlers/api/system"
	"app/handlers/api/teams"
	"app/internal/access"
	"app/internal/api"
	"go.laravel.com/crypt"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func Router(a *api.App) (*routing.Router, error) {
	routes := routing.New()
	routes.Handle("GET /api/health", http.HandlerFunc(a.Health))
	routes.Handle("GET /api/v1/health", http.HandlerFunc(a.Health))
	routes.Handle("GET /api/v1/version", a.Protected(func(w http.ResponseWriter, r *http.Request, _ access.Principal) {
		system.Version(w, a.Version)
	}))
	project := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Serve(w, r, a.DB, p, r.PathValue("uuid"))
	})
	routes.Handle("GET /api/v1/projects", project)
	routes.Handle("GET /api/v1/projects/{uuid}", project)
	routes.Handle("GET /api/v1/projects/{uuid}/environments", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		projects.Environments(w, r, a.DB, p, r.PathValue("uuid"))
	}))
	routes.Handle("GET /api/v1/servers/{uuid}/resources", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		servers.Resources(w, r, a.DB, p, r.PathValue("uuid"))
	}))
	team := a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		teams.Show(w, r, a.DB, p)
	})
	for _, path := range []string{"tags", "teams", "teams/current", "team"} {
		routes.Handle("GET /api/v1/"+path, team)
	}
	if a.Extended {
		a.RegisterControls(routes)
		a.RegisterApps(routes)
		a.RegisterAudit(routes)
		a.RegisterBackups(routes)
		a.RegisterConfigLinks(routes)
		a.RegisterCredentials(routes)
		a.RegisterDatabases(routes)
		a.RegisterDeploys(routes)
		a.RegisterDestinations(routes)
		a.RegisterDNS(routes)
		a.RegisterEnvironment(routes)
		a.RegisterEnvs(routes)
		a.RegisterExport(routes)
		a.RegisterKeys(routes)
		a.RegisterMetrics(routes)
		a.RegisterNotifications(routes)
		a.RegisterProviders(routes)
		a.RegisterResources(routes)
		a.RegisterServers(routes)
		a.RegisterServices(routes)
		a.RegisterTasks(routes)
		a.RegisterTeams(routes)
		a.RegisterTransfer(routes)
		a.RegisterVulnerabilities(routes)
		a.RegisterWorkers(routes)
	}
	if a.ProjectWrites && a.Effects != nil {
		// Coolify fixes the cipher in config/app.php. Only new audit rows are
		// encrypted here, so the writer needs only the current application key.
		audit, err := crypt.New(os.Getenv("APP_KEY"), crypt.AES256CBC)
		if err != nil {
			return nil, errors.New("project writes require a valid AES-256-CBC APP_KEY")
		}
		if a.Extended {
			a.RegisterProjectCRUD(routes, audit)
		}
		routes.Handle("PATCH /api/v1/projects/{uuid}", a.Protected(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
			projects.Patch(w, r, a.DB, a.Effects, p, r.PathValue("uuid"), a.Cloud, audit)
		}))
	}
	if a.Effects != nil && (a.Writes && a.Extended || a.Webhooks) {
		if err := EnableWrites(a); err != nil {
			return nil, err
		}
		if a.Writes && a.Extended {
			a.RegisterWriteAreas(routes)
		}
		if a.Webhooks {
			a.RegisterWebhooks(routes)
		}
		if a.MCPServer {
			a.RegisterMCP(routes)
		}
	}
	return routes, nil
}

func Handler(a *api.App) (http.Handler, error) {
	routes, err := Router(a)
	if err != nil {
		return nil, err
	}
	return Kernel(a, routes)
}

func Kernel(a *api.App, routes *routing.Router) (http.Handler, error) {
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
	if a.MCP != nil {
		a.MCP.API = kernel
	}
	return kernel, nil
}
