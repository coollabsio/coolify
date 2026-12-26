package main

import (
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webservers"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) { app.Handle("server.canvas", serverCanvas) })
}

func serverCanvas(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	rememberCanvas(c, "server_resources")
	return webservers.Render(c, s, "server.canvas", "Canvas/Servers", inertia.P("title", s.Name+" > Canvas | Coolify",
		"canvas", dataset(c, s.TeamID, "endpoint", "/servers/"+s.UUID+"/canvas"),
		"listUrl", c.Path("server.resources", "server_uuid", s.UUID), "newServerUrl", nil))
}
