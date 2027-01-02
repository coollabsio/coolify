package bootstrap

import (
	"errors"
	"net/http"

	"app/internal/api"
	"app/internal/config"
	"app/routes"

	"go.laravel.com/crypt"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Router registers the routes that the settings of the app turn on.
func Router(a *api.App) (_ *routing.Router, err error) {
	if a.ProjectWrites && a.Effects != nil {
		// Coolify fixes the cipher in config/app.php. Only new audit rows are
		// encrypted here, so the writer needs only the current application key.
		audit, err := crypt.New(config.Get().App.Key, crypt.AES256CBC)
		if err != nil {
			return nil, errors.New("project writes require a valid AES-256-CBC APP_KEY")
		}
		a.Audit = audit
	}
	if a.Effects != nil && (a.Writes && a.Extended || a.Webhooks) {
		if err := EnableWrites(a); err != nil {
			return nil, err
		}
	}
	all := routing.New()
	// Each handler limits its own body. The default of 2 MB would refuse larger uploads, webhooks and server transfers first.
	r := api.NewRouter(a, all.Limits(web.Limits{Body: web.NoLimit, Uploads: web.NoLimit}))
	routes.API(r)
	routes.Webhooks(r)
	routes.MCP(r)
	return all, nil
}

func Handler(a *api.App) (http.Handler, error) {
	all, err := Router(a)
	if err != nil {
		return nil, err
	}
	return Kernel(a, all)
}

func Kernel(a *api.App, all *routing.Router) (http.Handler, error) {
	handler, err := all.Handler()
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
