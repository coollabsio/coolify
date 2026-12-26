package main

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/sentineltraffic"
	"app/internal/webauth"
	"app/internal/webtraffic"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("analytics", analyticsPage)
		app.Handle("analytics.data", analyticsData)
		app.Handle("dashboard.traffic", dashboardTraffic)
	})
}

func trafficState(c *webauth.Context, scoped string) (any, error) {
	env, err := environmentOf(c)
	if err != nil {
		return nil, err
	}
	return webtraffic.State(c, env, scoped)
}

func analyticsPage(c *webauth.Context) (*webauth.Response, error) {
	servers, err := webtraffic.Servers(c)
	if err != nil {
		return nil, err
	}
	state := inertia.Defer(func() (any, error) { return trafficState(c, "") })
	// Without a server that collects traffic no server is read, so the page does not wait.
	if webtraffic.Collecting(servers) == nil {
		if state, err = trafficState(c, ""); err != nil {
			return nil, err
		}
	}
	return c.Render("Fleet/Analytics", inertia.P("title", "Analytics | Coolify", "dataUrl", c.Path("analytics.data"), "analytics", state))
}

func analyticsData(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("range", "nullable", "string", "max:10"), apiwrite.F("server", "nullable", "string", "max:255"),
		apiwrite.F("app", "nullable", "string", "max:255"), apiwrite.F("scoped", "nullable", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	scoped := ""
	if in.Filled("scoped") {
		scoped = in.Text("scoped")
	}
	state, err := trafficState(c, scoped)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}

func dashboardTraffic(c *webauth.Context) (*webauth.Response, error) {
	servers, err := webtraffic.Servers(c)
	if err != nil {
		return nil, err
	}
	env, err := environmentOf(c)
	if err != nil {
		return nil, err
	}
	servers = webtraffic.Collecting(servers)
	var captures []sentineltraffic.Capture
	for _, s := range servers {
		client := &sentineltraffic.Client{Env: env, Server: s.Server, Range: webtraffic.Range(c)}
		capture, err := client.Summary(c)
		if err != nil {
			return nil, err
		}
		if capture != nil {
			captures = append(captures, *capture)
		}
	}
	return c.JSON(http.StatusOK, webtraffic.Summary(webtraffic.Range(c), len(servers), captures))
}
