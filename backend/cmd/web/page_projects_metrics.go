package main

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sentinelmetrics"
	"app/internal/webauth"
)

func init() {
	pages = append(pages, func(app *webauth.App) {
		app.Handle("metrics", metricsPage)
		app.Handle("metrics.data", metricsData)
		app.Handle("metrics.enable", enableMetrics)
	})
}

func metricsPage(c *webauth.Context) (*webauth.Response, error) {
	return c.Render("Fleet/Metrics", inertia.P("title", "Metrics | Coolify",
		"urls", inertia.P("data", c.Path("metrics.data"), "enable", c.Path("metrics.enable"), "servers", c.Path("server.index")),
		"metrics", inertia.Defer(func() (any, error) { return metricsState(c) })))
}

// metricsData answers a poll from the last answer when it is less than a minute old, because each answer reads every server.
func metricsData(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("range", "nullable", "string", "max:10"), apiwrite.F("server", "nullable", "string", "max:255"),
		apiwrite.F("cmetric", "nullable", "string", "max:20"), apiwrite.F("poll", "nullable", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if poll := in.Text("poll"); poll != "1" && poll != "true" {
		state, err := metricsState(c)
		if err != nil {
			return nil, err
		}
		return c.JSON(http.StatusOK, state)
	}
	env, err := environmentOf(c)
	if err != nil {
		return nil, err
	}
	filters, err := apiwrite.Encode([]any{c.Session.ID(), c.Team.ID, in.Get("range"), in.Get("server"), in.Get("cmetric")})
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("metrics-poll:%x", sha256.Sum256(filters))
	stored, err := env.Cache.GetValue(c, key)
	if err != nil {
		return nil, err
	}
	if stored != nil {
		return c.JSON(http.StatusOK, stored)
	}
	until := time.Now().Add(59 * time.Second)
	state, err := metricsState(c)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	value, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, err
	}
	if left := time.Until(until); left > 0 {
		if err := env.Cache.PutValue(c, key, value, left); err != nil {
			return nil, err
		}
	}
	return c.JSON(http.StatusOK, state)
}

// withoutMetrics is LoadFleetMetrics::serversWithoutMetrics().
func withoutMetrics(c *webauth.Context, servers []*fleetServer) (out []*fleetServer) {
	for _, s := range servers {
		if !s.metrics && s.SentinelEnabled() && c.Team.Admin() && s.Functional() {
			out = append(out, s)
		}
	}
	return out
}

func enableMetrics(c *webauth.Context) (*webauth.Response, error) {
	servers, err := teamFleet(c)
	if err != nil {
		return nil, err
	}
	enabled, failed, toasts := 0, []string{}, []inertia.Props{}
	for _, s := range withoutMetrics(c, servers) {
		err := c.Write(func(u *apiwrite.Unit) error {
			settings, err := u.ServerSettings(s.ID)
			if err != nil {
				return err
			}
			if err := settings.Set("is_metrics_enabled", true); err != nil {
				return err
			}
			if err := u.SaveQuietly(settings); err != nil {
				return err
			}
			u.RestartSentinel(s.ID)
			return u.Audit("ui.server.sentinel.updated", apiwrite.M("team_id", c.Team.ID, "server_uuid", s.UUID, "server_name", s.Name,
				"changed_fields", []any{"is_metrics_enabled"}))
		})
		if err != nil {
			log.Printf("could not enable the metrics of server %d: %v", s.ID, err)
			failed = append(failed, s.Name)
			continue
		}
		enabled++
	}
	toast := func(kind, title, text string) {
		toasts = append(toasts, inertia.P("type", kind, "title", title, "description", escape(text)))
	}
	if enabled > 0 {
		noun := "servers"
		if enabled == 1 {
			noun = "server"
		}
		toast("success", "Success", fmt.Sprintf("Metrics enabled on %d %s. Sentinel is starting, data shows in about one minute.", enabled, noun))
	}
	if len(failed) > 0 {
		toast("error", "Error", "Could not enable metrics on "+strings.Join(failed, ", ")+". Check the server settings and try again.")
	}
	state, err := metricsState(c)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toasts", toasts, "state", state))
}

// serverMetrics is a row of the fleet: what Sentinel of a server answered. summary is nil without an answer.
type serverMetrics struct {
	*fleetServer
	summary    *apiwrite.Map
	containers int64
}

func (m serverMetrics) get(name string) any {
	if m.summary == nil {
		return nil
	}
	return m.summary.Get(name)
}

func (m serverMetrics) number(name string) float64 { return apiwrite.Float(m.get(name)) }

type fleetContainer struct {
	sentinelmetrics.Container
	server *fleetServer
}

// value is the value of a column of the containers: cpu, memUsed, diskBytes or net.
func (f fleetContainer) value(column string) float64 {
	value := map[string]*float64{"cpu": f.CPU, "memUsed": f.Memory, "diskBytes": f.Disk, "net": f.Speed}[column]
	if value == nil {
		return 0
	}
	return *value
}

var containerColumns = map[string]string{"cpu": "cpu", "memory": "memUsed", "disk": "diskBytes", "network": "net"}

func round(value float64, places int) float64 {
	return math.Round(value*math.Pow10(places)) / math.Pow10(places)
}

func share(used, total float64) float64 {
	if total == 0 {
		return 0
	}
	return round(used/total*100, 1)
}

// pressure is PressureLevel: 0 is fine, 1 is a warning and 2 is an error.
func pressure(percent any, kind string) int {
	warning := 70.0
	if kind == "disk" {
		warning = 80
	}
	switch value := apiwrite.Float(percent); {
	case percent == nil || value < warning:
		return 0
	case value < 90:
		return 1
	}
	return 2
}

// fleetSeries are the points of each metric, one series for each server.
type fleetSeries map[string][]sentinelmetrics.Series

func (s fleetSeries) add(metric string, points sentinelmetrics.Series) {
	s[metric] = append(s[metric], points)
}

// merged is sumSeriesByBucket().
func (s fleetSeries) merged(metric string, average bool) sentinelmetrics.Series {
	sums, counts := map[float64]float64{}, map[float64]float64{}
	for _, series := range s[metric] {
		for _, point := range series {
			sums[point[0]] += point[1]
			counts[point[0]]++
		}
	}
	out := sentinelmetrics.Series{}
	for _, at := range slices.Sorted(maps.Keys(sums)) {
		value := sums[at]
		if average {
			value /= counts[at]
		}
		out = append(out, [2]float64{at, round(value, 2)})
	}
	return out
}

const sparkPoints = 40

// chart is BuildsMetricsChartPayload.
func (s fleetSeries) chart(span string) inertia.Props {
	cpu, memory, disk, load := s.merged("cpu", true), s.merged("memory", false), s.merged("disk", true), s.merged("load", true)
	received, sent := s.merged("networkRx", false), s.merged("networkTx", false)
	sums := map[float64]float64{}
	for _, point := range slices.Concat(received, sent) {
		sums[point[0]] += point[1]
	}
	network := sentinelmetrics.Series{}
	for _, at := range slices.Sorted(maps.Keys(sums)) {
		network = append(network, [2]float64{at, sums[at]})
	}
	seen := map[float64]bool{}
	for _, point := range slices.Concat(cpu, memory, disk, network) {
		seen[point[0]] = true
	}
	times := slices.Sorted(maps.Keys(seen))
	if count := len(times); count > sparkPoints {
		var kept []float64
		for i := range sparkPoints {
			kept = append(kept, times[int(math.Round(float64(i*(count-1))/(sparkPoints-1)))])
		}
		times = slices.Compact(kept)
	}
	spark := func(points sentinelmetrics.Series) []any {
		values, out := map[float64]float64{}, []any{}
		for _, point := range points {
			values[point[0]] = point[1]
		}
		for _, at := range times {
			value, ok := values[at]
			out = append(out, number(value, ok))
		}
		return out
	}
	if times == nil {
		times = []float64{}
	}
	return inertia.P("range", span, "cpu", cpu, "memory", memory, "disk", disk, "load", load, "networkRx", received, "networkTx", sent,
		"sparkCategories", times, "cpuSpark", spark(cpu), "memSpark", spark(memory), "diskSpark", spark(disk), "netSpark", spark(network))
}

// readFleet is LoadFleetMetrics::handle().
func readFleet(c *webauth.Context, targets []*fleetServer, span string) ([]serverMetrics, []fleetContainer, fleetSeries, error) {
	env, err := environmentOf(c)
	if err != nil {
		return nil, nil, nil, err
	}
	hosts := map[*fleetServer]*sentinelmetrics.Host{}
	var reading []*sentinelmetrics.Host
	for _, s := range targets {
		if env.Functional(s.Server) {
			hosts[s] = &sentinelmetrics.Host{Env: env, Server: s.Server, Range: span}
			reading = append(reading, hosts[s])
		}
	}
	if err := sentinelmetrics.Prefetch(c, reading, true, "cpu", "memory", "disk", "load", "network"); err != nil {
		return nil, nil, nil, err
	}
	var rows []serverMetrics
	var containers []fleetContainer
	series := fleetSeries{}
	for _, s := range targets {
		host, row := hosts[s], serverMetrics{fleetServer: s}
		if host != nil {
			row.summary = host.Summary(c)
			for _, metric := range []string{"cpu", "memory", "disk", "load"} {
				// A Sentinel without a summary still has the history of the CPU and the memory.
				if row.summary != nil || metric == "cpu" || metric == "memory" {
					series.add(metric, host.History(c, metric, sentinelmetrics.Fields[metric]))
				}
			}
		}
		if row.summary != nil {
			current := host.Containers(c)
			row.containers = int64(len(current))
			for _, container := range current {
				containers = append(containers, fleetContainer{container, s})
			}
			series.add("networkRx", host.History(c, "network", "rxBytesPerSec"))
			series.add("networkTx", host.History(c, "network", "txBytesPerSec"))
		}
		rows = append(rows, row)
	}
	return rows, containers, series, nil
}

func metricsState(c *webauth.Context) (inertia.Props, error) {
	choose := func(name, fallback string, allowed ...string) string {
		if value := c.Input.String(name); slices.Contains(allowed, value) {
			return value
		}
		return fallback
	}
	span := choose("range", "24h", "24h", "7d", "30d")
	metric := choose("cmetric", "cpu", "cpu", "memory", "disk", "network")
	all, err := teamFleet(c)
	if err != nil {
		return nil, err
	}
	var servers []*fleetServer
	options := []inertia.Props{}
	for _, s := range all {
		if s.metrics {
			servers = append(servers, s)
			options = append(options, option(s.UUID, s.Name))
		}
	}
	targets, chosen := servers, c.Input.String("server")
	if i := slices.IndexFunc(servers, func(s *fleetServer) bool { return s.UUID == chosen }); i >= 0 {
		targets = servers[i : i+1]
	} else {
		chosen = ""
	}
	var enable any
	if len(servers) == 0 {
		switch ready := withoutMetrics(c, all); len(ready) {
		case 0:
		case 1:
			enable = "Enable metrics on " + phpvalue.Limit(ready[0].Name, 24)
		default:
			enable = fmt.Sprintf("Enable metrics on %d servers", len(ready))
		}
	}
	rows, containers, series, err := readFleet(c, targets, span)
	if err != nil {
		return nil, err
	}
	column := containerColumns[metric]
	slices.SortStableFunc(containers, func(a, b fleetContainer) int { return cmp.Compare(b.value(column), a.value(column)) })
	top, hottest, err := topContainers(c, containers[:min(20, len(containers))], column)
	if err != nil {
		return nil, err
	}
	return inertia.P("range", span, "serverUuid", chosen, "containerMetric", metric, "hasServers", len(servers) > 0, "serverOptions", options,
		"enableLabel", enable, "kpis", fleetTotals(rows), "hottest", hottest, "serverRows", metricsRows(c, rows), "topContainers", top,
		"chartData", series.chart(span)), nil
}

// fleetTotals is FleetMetricsAggregator::fleetKpis() as the tiles show it.
func fleetTotals(rows []serverMetrics) inertia.Props {
	online, reporting, attention, cpus, containers := 0, 0, 0, 0.0, int64(0)
	sums := map[string]float64{}
	for _, row := range rows {
		if row.Functional() {
			online++
		}
		if row.summary == nil {
			continue
		}
		reporting++
		containers += row.containers
		if row.get("cpu") != nil {
			cpus++
		}
		for _, name := range []string{"cpu", "memUsed", "memTotal", "diskUsed", "diskTotal", "netRx", "netTx"} {
			sums[name] += row.number(name)
		}
		if pressure(row.get("cpu"), "cpu")+pressure(share(row.number("memUsed"), row.number("memTotal")), "memory")+pressure(row.get("diskPercent"), "disk") > 0 {
			attention++
		}
	}
	average := 0.0
	if cpus > 0 {
		average = round(sums["cpu"]/cpus, 1)
	}
	return inertia.P("serversOnline", online, "serversTotal", len(rows), "serversReporting", reporting, "needsAttention", attention, "cpuApproximate", cpus > 1,
		"cpu", percentText(average), "memory", percentText(share(sums["memUsed"], sums["memTotal"])), "disk", percentText(share(sums["diskUsed"], sums["diskTotal"])),
		"network", phpvalue.FormatBytes(sums["netRx"]+sums["netTx"])+"/s", "containers", phpvalue.CompactNumber(containers))
}

var (
	pressureText = []string{"text-black dark:text-fg", "text-orange-500 dark:text-warning", "text-red-500 dark:text-red-400"}
	pressureBar  = []string{"bg-neutral-400 dark:bg-white/30", "bg-orange-500 dark:bg-warning", "bg-red-500 dark:bg-red-400"}
)

func metricsRows(c *webauth.Context, rows []serverMetrics) []inertia.Props {
	usage := func(percent any, kind string) inertia.Props {
		text, width, level := "-", 0.0, pressure(percent, kind)
		if percent != nil {
			value := apiwrite.Float(percent)
			text, width = percentText(value), min(100, round(value, 1))
		}
		return inertia.P("text", text, "textClass", pressureText[level], "barClass", pressureBar[level], "width", width)
	}
	rows = slices.Clone(rows)
	order := func(row serverMetrics) float64 {
		if row.get("cpu") == nil {
			return -1
		}
		return row.number("cpu")
	}
	slices.SortStableFunc(rows, func(a, b serverMetrics) int { return cmp.Compare(order(b), order(a)) })
	out := []inertia.Props{}
	for _, row := range rows {
		var memory, network, containers any
		if total := row.number("memTotal"); total != 0 {
			memory = share(row.number("memUsed"), total)
		}
		load, networkText, containersText := "-", "-", any("-")
		if row.get("load1") != nil {
			load = phpvalue.NumberFormat(row.number("load1"), 2)
		}
		if row.get("netRx") != nil {
			speed := row.number("netRx") + row.number("netTx")
			network, networkText = speed, phpvalue.FormatBytes(speed)+"/s"
		}
		if row.summary != nil {
			containers, containersText = row.containers, row.containers
		}
		out = append(out, inertia.P("uuid", row.UUID, "name", row.Name, "url", c.Path("server.metrics", "server_uuid", row.UUID),
			"online", row.Functional(), "reporting", row.summary != nil,
			"cpu", usage(row.get("cpu"), "cpu"), "memory", usage(memory, "memory"), "disk", usage(row.get("diskPercent"), "disk"),
			"load", load, "network", networkText, "containers", containersText,
			"sort", inertia.P("name", row.Name, "cpu", row.get("cpu"), "memory", memory, "disk", row.get("diskPercent"), "load", row.get("load1"),
				"network", network, "containers", containers)))
	}
	return out
}

// containerMeta is what the table shows of the resource of a container.
type containerMeta struct {
	name        string
	image, link any
}

// containersOf finds the resources of the current team for the ids of containers. A resource of another team is not found.
func containersOf(c *webauth.Context, ids []string) (map[string]containerMeta, error) {
	found := map[string]containerMeta{}
	if len(ids) == 0 {
		return found, nil
	}
	for _, table := range slices.Concat(canvasTables, []string{"service_databases"}) {
		image, from := "r.image", ""
		switch table {
		case "applications":
			image = "r.docker_registry_image_name"
		case "services":
			image = "NULL"
		case "service_databases":
			from = " JOIN services s ON s.id=r.service_id AND s.deleted_at IS NULL JOIN environments e ON e.id=s.environment_id"
		}
		if from == "" {
			from = " JOIN environments e ON e.id=r.environment_id"
		}
		err := scan(c, "SELECT r.uuid,r.name,COALESCE("+image+",''),p.uuid,e.uuid FROM "+table+" r"+from+
			" JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND r.deleted_at IS NULL AND r.uuid=ANY($2) ORDER BY r.id", func(rows *sql.Rows) error {
			var uuid, name, image, project, environment string
			if err := rows.Scan(&uuid, &name, &image, &project, &environment); err != nil {
				return err
			}
			if _, known := found[uuid]; known {
				return nil
			}
			meta := containerMeta{name: name}
			if image != "" && image != "0" {
				meta.image = image
			}
			if table == "applications" {
				meta.link = c.Path("project.application.metrics", "project_uuid", project, "environment_uuid", environment, "application_uuid", uuid)
			}
			found[uuid] = meta
			return nil
		}, c.Team.ID, ids)
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func topContainers(c *webauth.Context, top []fleetContainer, column string) (rows []inertia.Props, hottest any, err error) {
	columns := []string{"cpu", "memUsed", "diskBytes", "net"}
	highest := map[string]float64{"cpu": 1, "memUsed": 1, "diskBytes": 1, "net": 1}
	var ids []string
	for _, container := range top {
		ids = append(ids, container.ID)
		for _, name := range columns {
			highest[name] = max(highest[name], container.value(name))
		}
	}
	found, err := containersOf(c, ids)
	if err != nil {
		return nil, nil, err
	}
	text := func(container fleetContainer, name string) string {
		switch value := container.value(name); name {
		case "cpu":
			return percentText(value)
		case "net":
			return phpvalue.FormatBytes(value) + "/s"
		default:
			return phpvalue.FormatBytes(value)
		}
	}
	rows = []inertia.Props{}
	for i, container := range top {
		meta, known := found[container.ID]
		if !known {
			meta.name = container.ID
		}
		if i == 0 {
			hottest = inertia.P("name", meta.name, "value", text(container, column))
		}
		var cells []inertia.Props
		sorts := inertia.P("name", meta.name, "server", container.server.Name)
		for _, name := range columns {
			value := container.value(name)
			cells = append(cells, inertia.P("key", name, "pct", min(100, round(value/highest[name]*100, 1)), "text", text(container, name)))
			sorts = append(sorts, inertia.P(name, value)...)
		}
		rows = append(rows, inertia.P("key", container.server.UUID+"-"+container.ID, "name", meta.name, "image", meta.image, "link", meta.link,
			"server", container.server.Name, "cells", cells, "sort", sorts))
	}
	return rows, hottest, nil
}
