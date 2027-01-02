package canvas

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"app/handlers/web/servers"
	"app/internal/apiwrite"
	"app/internal/canvasview"
	"app/internal/inertia"
	logospkg "app/internal/logos"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/webauth"
)

func Deploy(c *webauth.Context) (*webauth.Response, error) {
	catalog, err := logospkg.Templates(c)
	if err != nil {
		return nil, err
	}
	creates, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	names, logos := [][2]string{}, inertia.Props{}
	for _, entry := range catalog {
		names = append(names, [2]string{entry.Key, apiwrite.Headline(entry.Key)})
		if logo, ok := logospkg.Service(c, catalog, entry.Key, "").(inertia.Props); ok {
			logos = append(logos, inertia.Prop{Name: entry.Key, Value: []any{logo.Get("src"), logo.Get("fallback"), logo.Get("dark")}})
		}
	}
	slices.SortStableFunc(names, func(a, b [2]string) int {
		return phpvalue.Compare(phpvalue.ASCIILower(a[1]), phpvalue.ASCIILower(b[1]))
	})
	files, err := filepath.Glob(filepath.Join(logospkg.PublicDirectory(), "svgs/resources/*.svg"))
	if err != nil {
		return nil, err
	}
	named := inertia.Props{}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".svg")
		named = append(named, inertia.Prop{Name: name, Value: logospkg.URL(c, name)})
	}
	var icons any = named
	if len(named) == 0 {
		icons = []any{}
	}
	add := "0"
	if creates {
		add = "1"
	}
	return c.Render("Canvas/Deploy", inertia.P("title", "Deploy canvas | Coolify", "serviceTemplates", names, "serviceLogos", logos, "resourceLogos", icons,
		"canvas", inertia.P("team", strconv.FormatInt(c.Team.ID, 10), "canAdd", add)))
}

func Servers(c *webauth.Context) (*webauth.Response, error) {
	canvasview.Remember(c, "servers")
	writes, err := places.WritesTeam(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Canvas/Servers", inertia.P("title", "Servers > Canvas | Coolify", "serverLayout", nil, "canvas", canvasview.Dataset(c, c.Team.ID, "endpoint", "/servers/canvas"),
		"listUrl", c.Path("server.index"), "newServerUrl", canvasview.LinkIf(c, writes, "server.create")))
}

func Server(c *webauth.Context) (*webauth.Response, error) {
	s, err := servers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	canvasview.Remember(c, "server_resources")
	return servers.Render(c, s, "server.canvas", "Canvas/Servers", inertia.P("title", s.Name+" > Canvas | Coolify",
		"canvas", canvasview.Dataset(c, s.TeamID, "endpoint", "/servers/"+s.UUID+"/canvas"),
		"listUrl", c.Path("server.resources", "server_uuid", s.UUID), "newServerUrl", nil))
}
