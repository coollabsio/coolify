package servers

import (
	"fmt"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/sentinelmetrics"
	"app/internal/serversetup"
	"app/internal/webaction"
	"app/internal/webauth"
)

func (s *Server) metrics(c *webauth.Context) (*sentinelmetrics.Source, error) {
	env, err := webaction.Environment(c)
	return &sentinelmetrics.Source{Env: env, Server: s.Server, Enabled: s.Is("is_metrics_enabled"), Class: webaction.ServerClass, UUID: s.UUID}, err
}

// MetricsData is ServerMetricsController::data().
func MetricsData(c *webauth.Context) (*webauth.Response, error) {
	s, err := findOrPlain404(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("interval", "required", "integer", "in:5,10,30,60,720,10080,43200")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	minutes := int(apiwrite.Int(in.Text("interval")))
	seconds := int64(60)
	if minutes <= 60 {
		seconds = 5
	}
	allowed, wait, err := c.Limit(fmt.Sprintf("metrics-poll:%d:server:%s:%d", c.User.ID, s.UUID, minutes), 1, seconds-1)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return c.JSON(http.StatusOK, inertia.P("throttled", true, "retryAfter", max(1, wait)))
	}
	source, err := s.metrics(c)
	if err == nil {
		err = source.Prefetch(c, []string{"cpu", "memory", "disk", "load", "network"}, minutes)
	}
	var cpu, memory sentinelmetrics.Series
	if err == nil {
		cpu, err = source.CPU(minutes)
	}
	if err == nil {
		memory, err = source.Memory(minutes)
	}
	if err != nil {
		text, ok := webaction.Message(err)
		if !ok {
			return nil, err
		}
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", serversetup.EscapeHTML(text)))
	}
	// An older Sentinel does not have the other metrics: the page then shows the CPU and the memory only.
	disk, _ := source.Disk(minutes)
	load, _ := source.Load(minutes)
	rx, tx, _ := source.Network(minutes)
	return c.JSON(http.StatusOK, inertia.P("cpuSeries", cpu, "memorySeries", memory, "diskSeries", disk, "loadSeries", load,
		"networkRxSeries", orEmpty(rx), "networkTxSeries", orEmpty(tx)))
}

func orEmpty(series sentinelmetrics.Series) sentinelmetrics.Series {
	if series == nil {
		return sentinelmetrics.Series{}
	}
	return series
}

// DashboardMetrics is ServerController::dashboardMetrics().
func DashboardMetrics(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	if !s.Functional() {
		return c.Empty(http.StatusNoContent), nil
	}
	const minutes = 10
	source, err := s.metrics(c)
	if err != nil {
		return nil, err
	}
	if err := source.Prefetch(c, []string{"cpu", "memory"}, minutes); err != nil {
		return nil, err
	}
	cpu, cpuErr := source.CPU(minutes)
	memory, memoryErr := source.Memory(minutes)
	if cpuErr != nil || memoryErr != nil {
		return c.Empty(http.StatusNoContent), nil
	}
	return c.JSON(http.StatusOK, inertia.P("cpu", cpu, "memory", memory))
}
