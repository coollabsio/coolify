package main

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sentinelmetrics"
	"app/internal/serverstate"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		app.Handle("usage", usagePage)
		app.Handle("usage.live", usageLive)
	})
}

// environmentOf is what the code for servers needs, for one request.
func environmentOf(c *webauth.Context) (*serverstate.Env, error) {
	service := c.Acting()
	cache, err := service.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("the dashboard needs the Redis cache")
	}
	return &serverstate.Env{DB: c.App.DB, Cache: redis, Remote: service.Remote, Queue: service.Queue, Write: service, Now: c.App.Now, Cloud: service.Cloud,
		Version: c.App.Version, Root: cmp.Or(webshell.Directories.Root, ".."), Storage: remote.ConfigFromEnv().StorageDir}, nil
}

var usageStatuses = [][2]string{{"needs_attention", "Needs attention"}, {"unreachable", "Unreachable"}, {"healthy", "Healthy"}}

// liveUsage is what a server answered now.
type liveUsage struct{ summary, host *usage }

func (s *fleetServer) readsMetrics() bool {
	return s.metrics && s.SentinelEnabled() && s.connection().connected
}

// readLive is FleetUsageRows::readLive(). A server that does not answer has no values.
func readLive(c *webauth.Context, env *serverstate.Env, servers []*fleetServer) (map[int64]liveUsage, error) {
	out, reading := map[int64]liveUsage{}, map[int64]*sentinelmetrics.Host{}
	var hosts []*sentinelmetrics.Host
	for _, s := range servers {
		if s.IsTransferredAway() || !s.readsMetrics() {
			continue
		}
		summary, err := s.freshUsage(c, env, "summary")
		if err != nil {
			return nil, err
		}
		host, err := s.freshUsage(c, env, "host")
		if err != nil {
			return nil, err
		}
		if summary == nil || host == nil {
			reading[s.ID] = &sentinelmetrics.Host{Env: env, Server: s.Server, Range: "1h"}
			hosts = append(hosts, reading[s.ID])
		}
	}
	if err := sentinelmetrics.Prefetch(c, hosts, false, "cpu", "memory"); err != nil {
		return nil, err
	}
	at := env.Now()
	for id, host := range reading {
		answer := liveUsage{}
		if values := host.Summary(c); values != nil {
			answer.summary = &usage{values, at}
		}
		if values := host.Usage(c); values != nil {
			answer.host = &usage{values, at}
		}
		out[id] = answer
	}
	return out, nil
}

// usageState is the `usage` prop: FleetUsageRows::rows() with what each row prints. live is nil before the live read.
func usageState(c *webauth.Context, checks *dashboardChecks, readNow bool) (inertia.Props, error) {
	servers, err := checks.servers()
	if err != nil {
		return nil, err
	}
	env, err := environmentOf(c)
	if err != nil {
		return nil, err
	}
	var live map[int64]liveUsage
	if readNow {
		if live, err = readLive(c, env, servers); err != nil {
			return nil, err
		}
	}
	rows := []inertia.Props{}
	for _, s := range servers {
		if s.IsTransferredAway() {
			continue
		}
		row, err := usageRow(c, checks, env, s, live[s.ID], !readNow)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return inertia.P("hasServers", len(rows) > 0, "rows", rows), nil
}

func number(value float64, ok bool) any {
	if !ok {
		return nil
	}
	return value
}

func usageRow(c *webauth.Context, checks *dashboardChecks, env *serverstate.Env, s *fleetServer, live liveUsage, loading bool) (inertia.Props, error) {
	state, metrics, now := s.connection(), s.readsMetrics(), c.App.Now()
	pick := func(kind string, read *usage) (*usage, any, error) {
		if !metrics {
			return read, sourceNow(read), nil
		}
		pushed, err := s.freshUsage(c, env, kind)
		if err != nil || pushed == nil {
			return read, sourceNow(read), err
		}
		return pushed, "Reported by Sentinel " + phptime.Ago(pushed.at, now), nil
	}
	summary, summarySource, err := pick("summary", live.summary)
	if err != nil {
		return nil, err
	}
	host, hostSource, err := pick("host", live.host)
	if err != nil {
		return nil, err
	}
	var liveDisk *float64
	if percent, ok := summary.number("diskPercent"); ok {
		liveDisk = &percent
	}
	status := "unreachable"
	if state.connected {
		status = "healthy"
		items, err := checks.usageAttention(env, s, liveDisk, host)
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			status = "needs_attention"
		}
	}

	metric := func(value, peak, detail, tooltip any) inertia.Props {
		var text any
		if value != nil {
			text = percentText(apiwrite.Float(value))
		}
		return inertia.P("value", value, "peak", peak, "text", text, "detail", detail, "tooltip", tooltip)
	}
	cpuDetail := "1 h avg"
	cpuMax, hasPeak := host.number("cpuMax")
	if hasPeak {
		cpuDetail += " · peak " + percentText(cpuMax)
	}
	var memory, memoryPeak, memoryTooltip any
	total, _ := summary.number("memTotal")
	used, _ := summary.number("memUsed")
	if total > 0 {
		memory = used / total * 100
		memoryTooltip = phpvalue.FormatBytes(used) + " / " + phpvalue.FormatBytes(total) + " · " + summarySource.(string)
	}
	memMax, hasMemory := host.number("memMax")
	if hasMemory {
		memoryPeak = "1 h peak " + percentText(memMax)
	}

	var disk any
	stored, err := storedUsage(c, env, s.ID, "disk")
	if err != nil {
		return nil, err
	}
	threshold := s.diskThreshold()
	alert := "Alert at " + strconv.FormatInt(threshold, 10) + "%"
	diskProps := func(percent float64, tooltip any, detail string) inertia.Props {
		return inertia.P("percent", percent, "text", percentText(percent), "threshold", threshold, "tooltip", tooltip, "detail", detail)
	}
	if liveDisk != nil {
		disk = diskProps(*liveDisk, summarySource, alert)
	} else if percent, ok := stored.number("percent"); ok {
		age := phptime.Ago(stored.at, now)
		disk = diskProps(percent, "As of "+age, alert+" · "+age)
	}

	var load any
	if load15, ok := summary.number("load15"); ok {
		text, tooltip, over := phpvalue.NumberFormat(load15, 2), "Load average of the last 15 minutes", false
		if cpus, ok := host.number("cpuCount"); ok {
			unit := " cores"
			if cpus == 1 {
				unit = " core"
			}
			text += " / " + strconv.FormatFloat(cpus, 'f', -1, 64) + unit
			if over = load15 > cpus; over {
				tooltip += ", higher than the CPU count"
			}
		}
		load = inertia.P("text", text, "over", over, "tooltip", tooltip)
	}
	var action any
	if metrics {
		action = inertia.P("label", "Metrics", "href", c.Path("metrics")+"?server="+s.UUID)
	} else if !s.metrics && s.SentinelEnabled() && c.Team.Admin() {
		action = inertia.P("label", "Turn on metrics", "href", c.Path("server.sentinel", "server_uuid", s.UUID))
	}
	average, hasAverage := host.number("cpuAvg")
	return inertia.P("uuid", s.UUID, "name", s.Name, "ip", s.IP, "status", status, "href", c.Path("server.show", "server_uuid", s.UUID),
		"state", inertia.P("type", state.kind, "label", state.label, "connected", state.connected), "metrics", metrics, "pending", metrics && loading,
		"cpu", metric(number(average, hasAverage), number(cpuMax, hasPeak), cpuDetail, hostSource),
		"memory", metric(memory, number(memMax, hasMemory), memoryPeak, memoryTooltip), "disk", disk, "load", load, "action", action), nil
}

func sourceNow(read *usage) any {
	if read == nil {
		return nil
	}
	return "Read now"
}

func usagePage(c *webauth.Context) (*webauth.Response, error) {
	checks := newChecks(c)
	tabs, err := checks.tabs()
	if err != nil {
		return nil, err
	}
	state, err := usageState(c, checks, false)
	if err != nil {
		return nil, err
	}
	var options []inertia.Props
	for _, status := range usageStatuses {
		options = append(options, option(status[0], status[1]))
	}
	statuses := keep(queryList(c, "statuses"), func(value string) bool {
		return slices.ContainsFunc(usageStatuses, func(status [2]string) bool { return status[0] == value })
	})
	return c.Render("Fleet/Usage", inertia.P("title", "Usage | Coolify", "dashboardTabs", tabs,
		"filters", inertia.P("search", c.Input.String("search"), "statuses", statuses), "statusOptions", options, "usage", state,
		"urls", inertia.P("live", c.Path("usage.live"))))
}

func usageLive(c *webauth.Context) (*webauth.Response, error) {
	state, err := usageState(c, newChecks(c), true)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}
