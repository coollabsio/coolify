package servers

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/proxy"
	"app/internal/servers"
	"app/internal/serverstate"
	"app/models"
)

// The reply waits for the commands that write the proxy files.
const proxyReply = 5 * time.Minute

var proxyFields = []string{"redirect_enabled", "redirect_url", "unknown_host_status", "proxy_error_page",
	"generate_exact_labels", "traefik_certificate_resolver", "proxy_type"}

// orNull is $value ?: null.
func orNull(value any) any {
	if !apiwrite.Bool(value) {
		return nil
	}
	return value
}

func proxyPageSize(_ *apiwrite.Validation, _ string, value any) []string {
	if len(apiwrite.String(value)) > 1048576 {
		return []string{"The custom error page must not be larger than 1024 KB."}
	}
	return nil
}

func UpdateProxy(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	switch in.Get("proxy_error_page").(type) {
	case []any, *apiwrite.Map:
		return nil, errors.New("PHP cannot convert the array to a string for its size check")
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("redirect_enabled", "boolean"),
		apiwrite.F("redirect_url", "nullable|string", c.SafeWebhookURL(outbound.Rule{})),
		apiwrite.F("unknown_host_status", "integer|in:404,503"),
		apiwrite.F("proxy_error_page", "nullable|string", apiwrite.RuleFunc(proxyPageSize)),
		apiwrite.F("generate_exact_labels", "boolean"),
		apiwrite.F("traefik_certificate_resolver", "nullable|string|max:255|regex:/^[A-Za-z0-9_-]+$/"),
		apiwrite.F("proxy_type", "string|nullable"),
	).Extra(in, proxyFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	server, err := find(c)
	if err != nil {
		return nil, err
	}
	settings, err := models.SettingsOf(c.Ctx, server.ID())
	if err != nil {
		return nil, err
	}
	attributes := apiwrite.ServerProxy(server.Record)
	kind := in.Text("proxy_type")
	if in.Filled("proxy_type") && !servers.ValidProxyType(kind) {
		return nil, apiwrite.InvalidField("proxy_type", "Invalid proxy type.")
	}
	changesType := in.Filled("proxy_type") && !strings.EqualFold(kind, apiwrite.String(attributes.Get("type")))
	if changesType {
		if err := needsDeploy(c, "Changing the proxy type starts the new proxy on the server, so it needs a token with the deploy permission."); err != nil {
			return nil, err
		}
	}
	resolver := orNull(in.Get("traefik_certificate_resolver"))
	var savedResolver any
	if settings.TraefikCertificateResolver != nil {
		savedResolver = *settings.TraefikCertificateResolver
	}
	changesResolver := in.Has("traefik_certificate_resolver") && resolver != savedResolver
	if changesResolver || in.Has("redirect_enabled") || in.Has("redirect_url") || in.Has("proxy_error_page") {
		if err := needsDeploy(c, "Coolify applies the redirect, the error page, and the certificate resolver on the server at once, so they need a token with the deploy permission."); err != nil {
			return nil, err
		}
	}

	if in.Has("redirect_enabled") {
		attributes.Set("redirect_enabled", in.Boolean("redirect_enabled", false))
	}
	if in.Has("redirect_url") {
		attributes.Set("redirect_url", orNull(in.Get("redirect_url")))
	}
	if in.Has("unknown_host_status") {
		attributes.Set("unknown_host_status", apiwrite.Int(in.Get("unknown_host_status")))
	}
	if in.Has("proxy_error_page") {
		if err := server.Set("proxy_error_page", orNull(in.Get("proxy_error_page"))); err != nil {
			return nil, err
		}
	}
	changesRedirect := in.Has("redirect_enabled") || in.Has("redirect_url") || in.Has("unknown_host_status") || in.Has("proxy_error_page")
	if changesRedirect {
		if err := server.Set("proxy", attributes); err != nil {
			return nil, err
		}
		if err := c.Save(server.Record); err != nil {
			return nil, err
		}
	}
	labels := apiwrite.M()
	if in.Has("generate_exact_labels") {
		labels.Set("generate_exact_labels", in.Boolean("generate_exact_labels", false))
	}
	if in.Has("traefik_certificate_resolver") {
		labels.Set("traefik_certificate_resolver", resolver)
	}
	if err := models.Update(c.Ctx, settings, labels); err != nil {
		return nil, err
	}
	if changesType {
		current, err := models.Of[models.Server](server.Record)
		if err != nil {
			return nil, err
		}
		if err := servers.ChangeProxy(c.Unit, current, settings, kind); err != nil {
			return nil, err
		}
	}
	if changesRedirect || changesResolver {
		if err := applyProxyFiles(c, server.ID(), changesResolver); err != nil {
			return nil, err
		}
	}
	if err := c.Audit("api.server.proxy.updated", auditContext(c, server, "changed_fields", changed(in, proxyFields))); err != nil {
		return nil, err
	}
	return reply(c, server, "proxy")
}

// applyProxyFiles writes the saved settings to a server that Coolify can reach.
func applyProxyFiles(c *apiwrite.Call, id int64, dashboard bool) error {
	if err := c.Commit(); err != nil {
		return err
	}
	env := &serverstate.Env{DB: c.DB, Remote: c.Remote, Write: c.Service, Now: c.Now, Cloud: c.Cloud}
	state, err := serverstate.Load(c.Ctx, c.DB, id)
	if err != nil || !env.Functional(state) {
		return err
	}
	c.SlowReply(proxyReply)
	files := proxy.Files{Env: env, Server: state}
	if err := files.SetupDefaultRedirect(c.Ctx); err != nil || !dashboard {
		return err
	}
	return files.SetupDashboard(c.Ctx)
}

func SaveProxyConfiguration(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := needsDeploy(c, "Coolify applies the proxy configuration on the server, so it needs a token with the deploy permission."); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("configuration", "required|string")).Extra(in, "configuration"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	server, err := find(c)
	if err != nil {
		return nil, err
	}
	configuration := in.Text("configuration")
	if decoded, err := base64.StdEncoding.DecodeString(configuration); err == nil && base64.StdEncoding.EncodeToString(decoded) == configuration {
		if !utf8.Valid(decoded) {
			return nil, apiwrite.InvalidField("configuration", "The configuration should be valid base64-encoded UTF-8 text.")
		}
		configuration = string(decoded)
	}
	if apiwrite.Blank(configuration) {
		return nil, apiwrite.InvalidField("configuration", "The configuration field is required.")
	}
	if _, ok, err := functional(c, server); err != nil {
		return nil, err
	} else if !ok {
		return nil, apiwrite.FailMessage(400, "Server is not functional.")
	}
	model, err := models.Find[models.Server](c.Ctx, server.ID())
	if err == nil && model == nil {
		err = apiwrite.NotFound("Server")
	}
	if err != nil {
		return nil, err
	}
	current, err := proxy.Open(c.Unit, model)
	if err != nil {
		return nil, err
	}
	c.SlowReply(proxyReply)
	err = current.Save(configuration, "api")
	var ports *proxy.ConfigurationError
	var name *proxy.InvalidContainerName
	if errors.As(err, &ports) || errors.As(err, &name) {
		return nil, apiwrite.Fail(422, apiwrite.M("message", err.Error(), "errors", apiwrite.M("configuration", []string{err.Error()})))
	}
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.server.proxy.configuration_saved", auditContext(c, server)); err != nil {
		return nil, err
	}
	fields, err := show(c, server, "proxy")
	if err != nil {
		return nil, err
	}
	fields.Set("message", "Proxy configuration saved.")
	return apiwrite.JSON(200, fields)
}

func RestartProxy(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("manageProxy", server); err != nil {
		return nil, err
	}
	if _, ok, err := functional(c, server); err != nil {
		return nil, err
	} else if !ok {
		return nil, apiwrite.FailMessage(400, "Server is not functional.")
	}
	c.Dispatch(handoff.Job{Class: `App\Jobs\RestartProxyJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	if err := c.Audit("api.server.proxy.restarted", auditContext(c, server)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Proxy restart queued.")
}

func replyRead(w http.ResponseWriter, result any, err error, missing string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		result = map[string]string{"message": missing}
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		result = map[string]string{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(result)
}

func Proxy(c *api.Context) {
	result, err := ProxySettings(c.R.Context(), c.DB, c.P, c.R.PathValue("uuid"))
	replyRead(c.W, result, err, "Server not found.")
}

// ProxySettings is the reply of the proxy routes of a server. db is a *sql.DB or a *sql.Tx.
func ProxySettings(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, p access.Principal, server string) (map[string]any, error) {
	var kind, status, redirectURL, page, resolver, configuration *string
	var redirect, exact bool
	var unknown int
	// Read only saved settings. Never fetch the configuration from the host.
	err := db.QueryRowContext(ctx, `
		SELECT s.proxy->>'type',s.proxy->>'status',
			CASE WHEN s.proxy->'redirect_enabled' IS NULL THEN true
			     ELSE COALESCE(s.proxy->>'redirect_enabled' NOT IN ('false','0',''),false) END,
			s.proxy->>'redirect_url',
			CASE WHEN s.proxy->>'unknown_host_status'='404' THEN 404 ELSE 503 END,
			s.proxy_error_page,COALESCE(ss.generate_exact_labels,false),ss.traefik_certificate_resolver,
			CASE WHEN $3 THEN s.proxy->>'last_saved_proxy_configuration' END
		FROM servers s LEFT JOIN server_settings ss ON ss.server_id=s.id
		WHERE s.team_id=$1 AND s.uuid=$2 AND s.deleted_at IS NULL`, p.TeamID, server, p.Sensitive).Scan(
		&kind, &status, &redirect, &redirectURL, &unknown, &page, &exact, &resolver, &configuration)
	if resolver != nil && (*resolver == "none" || strings.TrimSpace(*resolver) == "") {
		resolver = nil
	}
	result := map[string]any{
		"proxy_type": kind, "status": status, "redirect_enabled": redirect, "redirect_url": redirectURL,
		"unknown_host_status": unknown, "proxy_error_page": page, "generate_exact_labels": exact, "traefik_certificate_resolver": resolver,
	}
	if p.Sensitive {
		if configuration != nil && strings.TrimSpace(*configuration) == "" {
			configuration = nil
		}
		result["configuration"] = configuration
	}
	return result, err
}
