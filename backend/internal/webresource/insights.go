package webresource

import (
	"errors"
	"strconv"
	"strings"

	"app/internal/inertia"
)

func init() {
	AddSection(Section{Routes: []string{"project.application.metrics", "project.database.metrics"}, Component: "Metrics", Props: metricsProps})
	AddSection(Section{Routes: []string{"project.application.analytics", "project.service.analytics"}, Component: "Analytics", Props: analyticsProps})
}

// hostFlag reads a switch of a server and its uuid.
func (p *Page) hostFlag(id int64, column string) (enabled bool, uuid string, err error) {
	if column != "is_metrics_enabled" && column != "is_traffic_analytics_enabled" {
		return false, "", errors.New("unknown server setting")
	}
	err = p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT COALESCE(c."+column+",false),s.uuid FROM servers s LEFT JOIN server_settings c ON c.server_id=s.id WHERE s.id=$1", id).Scan(&enabled, &uuid)
	return enabled, uuid, err
}

func (p *Page) deploying() (bool, error) {
	return p.Unit.Exists("application_deployment_queues WHERE application_id=$1 AND status IN ('in_progress','queued')", strconv.FormatInt(p.Record.ID(), 10))
}

// showsMetrics is ResourceMetricsContainers::isRunning().
func (p *Page) showsMetrics() (bool, error) {
	status, err := p.status()
	if err != nil {
		return false, err
	}
	if p.Type == "application" && p.Record.Text("build_pack") == "dockercompose" {
		if !strings.HasPrefix(status, "exited") {
			return true, nil
		}
		return p.deploying()
	}
	return strings.Contains(status, "running"), nil
}

func metricsProps(p *Page) (inertia.Props, error) {
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, errors.New("the resource has no server")
	}
	enabled, uuid, err := p.hostFlag(host.ID, "is_metrics_enabled")
	if err != nil {
		return nil, err
	}
	running, err := p.showsMetrics()
	state := "running"
	switch {
	case !enabled:
		state = "disabled"
	case !running:
		state = "stopped"
	}
	return inertia.P("state", state, "urls", inertia.P(
		"serverMetrics", p.Path("server.metrics", "server_uuid", uuid),
		"data", p.Path("resource.insights.metrics", "type", p.Type, "uuid", p.Record.UUID()))), err
}

// trafficHost is TrafficResource::server().
func (p *Page) trafficHost() (*Host, error) {
	host, err := p.Host()
	if err == nil && host == nil && p.Type == "service" {
		return p.destinationHost()
	}
	return host, err
}

func analyticsProps(p *Page) (inertia.Props, error) {
	host, err := p.trafficHost()
	if err != nil {
		return nil, err
	}
	enabled, link := false, any(nil)
	if host != nil {
		var uuid string
		if enabled, uuid, err = p.hostFlag(host.ID, "is_traffic_analytics_enabled"); err != nil {
			return nil, err
		}
		link = p.Path("server.analytics", "server_uuid", uuid)
	}
	return inertia.P("enabled", enabled, "chartId", p.Type+"-analytics", "urls", inertia.P(
		"server", link, "data", p.Path("resource.insights.analytics", "type", p.Type, "uuid", p.Record.UUID()))), nil
}
