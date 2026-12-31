// Package terminal serves the terminal pages and starts terminal sessions: App\Http\Controllers\Web\Terminal,
// App\Actions\Terminal and TerminalSessionService. A session gives a shell on a server, so every step checks the access
// again: when the token is issued, when the terminal server redeems it, and while the shell runs.
package terminal

import (
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/resources"
	webservers "app/handlers/web/servers"
	"app/internal/apiwrite"
	settings "app/internal/config"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webaction"
	"app/internal/webauth"
)

const adminsOnly = "Access to terminal functionality is restricted to team administrators"

// config is ContainerTerminalController::config(): the address of the terminal server for the browser.
func config() inertia.Props {
	return inertia.P("protocol", settings.Get().Terminal.Protocol, "host", settings.Get().Terminal.Host, "port", settings.Get().Terminal.Port)
}

// Config is ContainerTerminalController::config() for the other terminal pages.
func Config() inertia.Props { return config() }

func title(name string) string { return phpvalue.Limit(name, 10) + " > Terminal | Coolify" }

func options(servers []*webservers.Server) []inertia.Props {
	out := []inertia.Props{}
	for _, s := range servers {
		out = append(out, inertia.P("uuid", s.UUID, "name", s.Name))
	}
	return out
}

// Index is TerminalController::index().
func Index(c *webauth.Context) (*webauth.Response, error) {
	servers, err := webservers.TerminalServers(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Terminal/Index", inertia.P(
		"title", "Terminal | Coolify",
		"servers", options(servers),
		"terminal", inertia.P("config", config(), "urls", inertia.P(
			"targets", c.Path("terminal.targets"), "connect", c.Path("terminal.connect"), "keepAlive", c.Path("terminal.auth")))))
}

type listedContainer struct{ uuid, name, server string }

// containers is ListTerminalTargets::containers(), sorted by name.
func containers(c *webauth.Context, servers []*webservers.Server) ([]listedContainer, error) {
	var out []listedContainer
	for _, s := range servers {
		names, err := s.RunningContainers(c)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			out = append(out, listedContainer{s.UUID + ":" + name, name, s.UUID})
		}
	}
	slices.SortStableFunc(out, func(a, b listedContainer) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// Targets is TerminalController::targets(). The servers are in the session team, where the middleware asks for an admin.
func Targets(c *webauth.Context) (*webauth.Response, error) {
	servers, err := webservers.TerminalServers(c)
	if err != nil {
		return nil, err
	}
	listed, failure := []inertia.Props{}, any(nil)
	found, err := containers(c, servers)
	if err != nil {
		text, ok := webaction.Message(err)
		if !ok {
			return nil, err
		}
		failure = text
	}
	for _, t := range found {
		listed = append(listed, inertia.P("uuid", t.uuid, "name", t.name, "serverUuid", t.server))
	}
	return c.JSON(http.StatusOK, inertia.P("servers", options(servers), "containers", listed, "error", failure))
}

var (
	targetRule = "max:512"
	modeRule   = apiwrite.F("mode", "nullable", "string", "in:shell,attach")
)

func validate(c *webauth.Context, rules ...apiwrite.FieldRules) error {
	if errs := c.Form().Validate(nil, rules...); errs.Any() {
		return webauth.Errors(errs)
	}
	return nil
}

func text(c *webauth.Context, field string) string {
	value, _ := c.Input[field].(string)
	return value
}

// Connect is TerminalController::connect(). A target "{server uuid}:{container name}" is a container, any other a server.
func Connect(c *webauth.Context) (*webauth.Response, error) {
	if err := validate(c, apiwrite.F("target", "required", "string", targetRule), modeRule); err != nil {
		return nil, err
	}
	target := text(c, "target")
	uuid, name, isContainer := strings.Cut(target, ":")
	if !isContainer {
		return issue(c, target, "", false, "")
	}
	servers, err := webservers.TerminalServers(c)
	if err != nil {
		return nil, err
	}
	// Only a running container that Targets lists.
	listed := false
	if i := slices.IndexFunc(servers, func(s *webservers.Server) bool { return s.UUID == uuid }); i >= 0 {
		found, err := containers(c, servers[i:i+1])
		if _, known := webaction.Message(err); err != nil && !known {
			return nil, err
		}
		listed = slices.ContainsFunc(found, func(t listedContainer) bool { return t.uuid == target })
	}
	if !listed {
		return refused(c, "The container is not running.")
	}
	return issue(c, uuid, name, true, text(c, "mode"))
}

// ServerPage is ContainerTerminalController::server().
func ServerPage(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	return webservers.Render(c, s, "server.command", "Server/Terminal", inertia.P(
		"title", title(s.Name),
		"terminal", inertia.P("config", config(), "serverName", s.Name, "available", s.Is("is_terminal_enabled") && s.Functional(), "urls", inertia.P(
			"connect", c.Path("terminal.container.connect", "type", "server", "uuid", s.UUID), "keepAlive", c.Path("terminal.auth")))))
}

// ResourcePage is ContainerTerminalController::resource().
func ResourcePage(c *webauth.Context) (response *webauth.Response, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		p, err := resources.Open(c, u)
		if err != nil {
			return err
		}
		link := func(route string) string {
			return c.Path("terminal.container."+route, "type", p.Type, "uuid", p.Record.UUID())
		}
		props, err := resources.Frame(p, "Terminal", "terminal", inertia.P("config", config(), "urls", inertia.P(
			"containers", link("containers"), "connect", link("connect"), "keepAlive", c.Path("terminal.auth"))))
		if err != nil {
			return err
		}
		response, err = c.Render("Resource/Terminal", props)
		return err
	})
	return response, err
}

// Auth answers the terminal server that the browser session is an admin in its team. The middleware checked it.
func Auth(c *webauth.Context) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("authenticated", true))
}

// AuthIPs lists the servers that the terminal server accepts for this browser session.
func AuthIPs(c *webauth.Context) (*webauth.Response, error) {
	rows, err := c.App.DB.QueryContext(c, `SELECT s.ip FROM servers s JOIN server_settings t ON t.server_id=s.id
 WHERE s.team_id=$1 AND s.deleted_at IS NULL AND t.is_terminal_enabled ORDER BY s.ctid`, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	addresses := []string{}
	for rows.Next() {
		var ip string
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		if ip != "" && ip != "0" {
			addresses = append(addresses, ip)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	nodes, err := c.App.DB.QueryContext(c, `SELECT ip FROM nodes WHERE team_id=$1 AND is_reachable AND is_usable ORDER BY id`, c.Team.ID)
	if err != nil {
		return nil, err
	}
	defer nodes.Close()
	for nodes.Next() {
		var ip string
		if err := nodes.Scan(&ip); err != nil {
			return nil, err
		}
		if ip != "" && ip != "0" {
			addresses = append(addresses, ip)
		}
	}
	if err := nodes.Err(); err != nil {
		return nil, err
	}
	if settings.Get().Local() {
		var unique []string
		for _, ip := range append(addresses, "coolify-testing-host", "host.docker.internal", "localhost", "127.0.0.1") {
			if !slices.Contains(unique, ip) {
				unique = append(unique, ip)
			}
		}
		addresses = unique
	}
	return c.JSON(http.StatusOK, inertia.P("ipAddresses", addresses))
}
