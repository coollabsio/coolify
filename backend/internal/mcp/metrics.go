package mcp

import (
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/sentinelmetrics"
	"app/internal/serverstate"
)

func init() {
	register("get_server_metrics", "read", serverMetrics)
	register("get_resource_metrics", "read", resourceMetrics)
}

const maxMetricMinutes = 43200

// environment is what the packages that talk to servers need.
func (c *call) environment() (*serverstate.Env, error) {
	acting := c.s.Write.ActingAsToken(c.r, c.p)
	cache, ok := acting.Remote.Cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("mcp: no Redis cache")
	}
	return &serverstate.Env{DB: acting.DB, Cache: cache, Remote: acting.Remote, Queue: acting.Queue, Write: acting, Now: (&apiwrite.Unit{Service: acting}).Now, Cloud: acting.Cloud,
		Version: c.s.Version, Root: c.s.Root, Storage: remote.ConfigFromEnv().StorageDir}, nil
}

func (c *call) minutes() (int64, *response, error) {
	value := any(int64(60))
	if c.args.Has("minutes") {
		value = c.args.Get("minutes")
	}
	minutes, ok := apiwrite.FilterInt(value)
	if !ok || minutes < 1 {
		refused, err := c.fail("minutes must be a positive integer.")
		return 0, refused, err
	}
	return minutes, nil, nil
}

func serverMetrics(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("server_uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	minutes, refused, err := c.minutes()
	if refused != nil || err != nil {
		return refused, err
	}
	minutes = min(minutes, maxMetricMinutes)
	id, refused, err := c.server(uuid)
	if refused != nil || err != nil {
		return refused, err
	}
	about, err := c.one("SELECT s.name,x.is_metrics_enabled FROM servers s JOIN server_settings x ON x.server_id=s.id WHERE s.id=$1", id)
	if err != nil {
		return nil, err
	}
	if about.Get("is_metrics_enabled") != true {
		return c.fail("Metrics are not enabled for this server. Enable Sentinel metrics in the server settings first.", "resource_uuid", uuid)
	}
	env, err := c.environment()
	if err != nil {
		return nil, err
	}
	server, err := serverstate.Load(c.ctx, c.s.DB, id)
	if err != nil {
		return nil, err
	}
	host := &sentinelmetrics.Host{Env: env, Server: server, Range: "30d"}
	switch {
	case minutes <= 1440:
		host.Range = "24h"
	case minutes <= 10080:
		host.Range = "7d"
	}
	since := env.Now().UnixMilli() - minutes*60_000
	summary := host.Summary(c.ctx)
	history := func(metric, field string) sentinelmetrics.Series {
		return sentinelmetrics.Since(host.History(c.ctx, metric, field), since)
	}
	rx, tx := history("network", "rxBytesPerSec"), history("network", "txBytesPerSec")
	series := m()
	for _, item := range [][2]string{{"cpu_percent", "cpu"}, {"memory_used_bytes", "memory"}, {"disk_used_percent", "disk"}, {"load1", "load"}} {
		series.Set(item[0], history(item[1], sentinelmetrics.Fields[item[1]]))
	}
	series.Set("network_rx_bytes_per_sec", rx)
	series.Set("network_tx_bytes_per_sec", tx)
	var current any
	if summary != nil {
		current = m("cpu_percent", summary.Get("cpu"), "memory_used_bytes", summary.Get("memUsed"), "memory_total_bytes", summary.Get("memTotal"),
			"disk_used_bytes", summary.Get("diskUsed"), "disk_total_bytes", summary.Get("diskTotal"), "disk_used_percent", summary.Get("diskPercent"),
			"load1", summary.Get("load1"), "network_rx_bytes_per_sec", summary.Get("netRx"), "network_tx_bytes_per_sec", summary.Get("netTx"))
	}
	return c.success(c.respond(m("server_uuid", uuid, "server_name", about.Get("name"), "online", summary != nil, "minutes", minutes,
		"bucket_seconds", sentinelmetrics.BucketMs(host.Range)/1000, "current", current, "series", series,
		"series_format", "[timestamp_ms, value] pairs, averaged per bucket"), nil, nil), "resource_uuid", uuid, "minutes", minutes)
}

func resourceMetrics(c *call) (*response, error) {
	kind, _ := c.args.Get("resource").(string)
	if !slices.Contains([]string{"application", "database"}, kind) {
		return c.fail("resource must be one of: application, database.")
	}
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	minutes, refused, err := c.minutes()
	if refused != nil || err != nil {
		return refused, err
	}
	found, refused, err := c.resource(kind)
	if refused != nil || err != nil {
		return refused, err
	}
	server, _, err := c.logServer(logSource{owner: found})
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, errors.New("mcp: the resource has no server")
	}
	settings, err := c.one("SELECT is_metrics_enabled,sentinel_metrics_history_days FROM server_settings WHERE server_id=$1", server.ID)
	if err != nil {
		return nil, err
	}
	if settings.Get("is_metrics_enabled") != true {
		return c.fail("Metrics are not enabled for the server of this resource. Enable Sentinel metrics in the server settings first.", "resource_uuid", uuid)
	}
	days := intOf(settings.Get("sentinel_metrics_history_days"))
	minutes = min(minutes, days*24*60)
	env, err := c.environment()
	if err != nil {
		return nil, err
	}
	source := &sentinelmetrics.Source{Env: env, Server: server, Enabled: true, Class: morph(found.model), UUID: found.uuid, Resource: true}
	series := m()
	for _, item := range []struct {
		name, kind string
		read       func(int) (sentinelmetrics.Series, error)
	}{{"cpu_percent", "cpu", source.CPU}, {"memory_mb", "memory", source.Memory}} {
		var points sentinelmetrics.Series
		if err = source.Prefetch(c.ctx, []string{item.kind}, int(minutes)); err == nil {
			points, err = item.read(int(minutes))
		}
		if err != nil {
			c.s.report(err)
			return c.fail("Failed to fetch metrics from Sentinel.", "resource_uuid", uuid)
		}
		if points == nil {
			points = sentinelmetrics.Series{}
		}
		series.Set(item.name, points)
	}
	return c.success(c.respond(m("resource", kind, "uuid", found.uuid, "name", found.name, "minutes", minutes, "retention_days", days, "series", series,
		"series_format", "[timestamp_ms, value] pairs"), nil, nil), "resource_uuid", uuid, "minutes", minutes)
}
