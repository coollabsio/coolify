package webresource

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sentinelmetrics"
	"app/internal/sentineltraffic"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/internal/webservers"
	"app/internal/webtraffic"
)

func init() {
	layoutRoutes["resource.layout.activity"] = layoutActivity
	layoutRoutes["resource.insights.metrics"] = metricsData
	layoutRoutes["resource.insights.analytics"] = analyticsData
}

// layoutActivity is ResourceLayoutController::activity(): the log of a start. The activity can belong to any resource that
// the user can change.
func layoutActivity(c *webauth.Context) (*webauth.Response, error) {
	if _, err := viewed(c, func(*Page) error { return nil }); err != nil {
		return nil, err
	}
	output, exit, err := webservers.Activity(c, c.Params["activity"])
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("output", output, "exitCode", exit))
}

// viewed reads the resource of a request in a transaction that ends before the caller waits for a server.
func viewed(c *webauth.Context, read func(*Page) error) (p *Page, err error) {
	return p, c.Write(func(u *apiwrite.Unit) error {
		if p, err = OpenUUID(c, u, c.Params["type"], c.Params["uuid"]); err != nil {
			return err
		}
		if err = p.Authorize("view"); err != nil {
			return err
		}
		return read(p)
	})
}

// chart is one request of the Metrics section.
type chart struct {
	source  *sentinelmetrics.Source
	server  *stopping.Server
	compose bool // The charts show one container of a Compose application.
	running bool
}

func (p *Page) chart() (*chart, error) {
	host, err := p.Host()
	if err != nil || host == nil {
		return nil, err
	}
	ch := &chart{source: &sentinelmetrics.Source{Class: p.Record.Model.Class, UUID: p.Record.UUID(), Resource: true},
		compose: p.Type == "application" && p.Record.Text("build_pack") == "dockercompose"}
	if ch.source.Enabled, _, err = p.hostFlag(host.ID, "is_metrics_enabled"); err != nil {
		return nil, err
	}
	if ch.source.Server, err = serverstate.Load(p.Unit.Ctx, p.Unit.Tx, host.ID); err != nil {
		return nil, err
	}
	ch.server = &stopping.Server{Server: ch.source.Server}
	ch.running, err = p.showsMetrics()
	return ch, err
}

// metricsData is MetricsSection::data().
func metricsData(c *webauth.Context) (*webauth.Response, error) {
	var ch *chart
	p, err := viewed(c, func(p *Page) (err error) {
		ch, err = p.chart()
		return err
	})
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("interval", "required", "integer", "in:5,10,30,60,720,10080,43200"),
		apiwrite.F("container", "nullable|string|max:255"))); err != nil {
		return nil, err
	}
	minutes, seconds := int(apiwrite.Int(in.Text("interval"))), int64(60)
	if minutes <= 60 {
		seconds = 5
	}
	allowed, wait, err := c.Limit(fmt.Sprintf("metrics-poll:%d:%s:%s:%d", c.User.ID, p.Type, p.Record.UUID(), minutes), 1, seconds-1)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return c.JSON(http.StatusOK, inertia.P("throttled", true, "retryAfter", max(1, wait)))
	}
	props, err := ch.read(c, minutes, in.Text("container"))
	if err == nil {
		return c.JSON(http.StatusOK, props)
	}
	text, ok := webservers.Escaped(err)
	if !ok {
		return nil, err
	}
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
}

func (ch *chart) read(c *webauth.Context, minutes int, requested string) (inertia.Props, error) {
	if ch == nil {
		return nil, webservers.Refusal("Call to a member function isMetricsEnabled() on null")
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	ch.source.Env = env
	var picker inertia.Props
	if ch.compose {
		options := []inertia.Props{}
		if !ch.running {
			return inertia.P("containers", options, "container", nil), nil
		}
		names, services, err := ch.containers(c, env)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			options = append(options, inertia.P("value", name, "label", services[name]))
		}
		if len(names) == 0 {
			return inertia.P("containers", options, "container", nil), nil
		}
		ch.source.Container = names[0]
		if services[requested] != "" {
			ch.source.Container = requested
		}
		picker = inertia.P("containers", options, "container", ch.source.Container)
	}
	if err := ch.source.Prefetch(c, []string{"cpu", "memory"}, minutes); err != nil {
		return nil, err
	}
	cpu, err := ch.source.CPU(minutes)
	if err != nil {
		return nil, err
	}
	memory, err := ch.source.Memory(minutes)
	return append(inertia.P("cpu", cpu, "memory", memory), picker...), err
}

// containers is ResourceMetricsContainers::running(): the names under which Sentinel stores the metrics of the running
// containers, in the order of their Compose services.
func (ch *chart) containers(c *webauth.Context, env *serverstate.Env) (names []string, services map[string]string, err error) {
	if !ch.server.Functional() {
		return nil, nil, nil
	}
	listed, err := stopping.Deps{Env: env}.ApplicationContainers(c, ch.server, ch.source.UUID, 0, false)
	if err != nil {
		return nil, nil, err
	}
	services = map[string]string{}
	for _, item := range listed {
		labels := dockerLabels(item.Labels)
		name := cmp.Or(labels["coolify.name"], item.Names)
		if item.State != "running" || !containerName.Match(name) {
			continue
		}
		if services[name] == "" {
			names = append(names, name)
		}
		services[name] = cmp.Or(labels["com.docker.compose.service"], name)
	}
	uses := map[string]int{}
	for service := range maps.Values(services) {
		uses[service]++
	}
	for name, service := range services {
		if uses[service] > 1 {
			services[name] = name
		}
	}
	slices.SortStableFunc(names, func(a, b string) int { return phpvalue.Compare(services[a], services[b]) })
	return names, services, nil
}

// analyticsData is AnalyticsSection::data(). data is null when the traffic could not be loaded.
func analyticsData(c *webauth.Context) (*webauth.Response, error) {
	var server *serverstate.Server
	var mode string
	p, err := viewed(c, func(p *Page) error {
		host, err := p.trafficHost()
		if err != nil || host == nil {
			return err
		}
		collects := false
		err = p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT is_traffic_analytics_enabled,COALESCE(traffic_ip_mode,'full') FROM server_settings WHERE server_id=$1", host.ID).Scan(&collects, &mode)
		if err == nil && collects {
			server, err = serverstate.Load(p.Unit.Ctx, p.Unit.Tx, host.ID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	span := webtraffic.Range(c)
	answer := func(data, problem any) (*webauth.Response, error) {
		return c.JSON(http.StatusOK, inertia.P("range", span, "data", data, "error", problem))
	}
	if server == nil {
		return answer(nil, nil)
	}
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	data, err := webtraffic.OfResource(c, env, server, mode, p.TeamID, p.Record.UUID(), span)
	if err == nil {
		return answer(data, nil)
	}
	if problem, ok := errors.AsType[sentineltraffic.Problem](err); ok {
		return answer(nil, E(string(problem)))
	}
	text, ok := webservers.Escaped(err)
	if !ok {
		return nil, err
	}
	return answer(nil, text)
}
