package nodes

import (
	"errors"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// Metrics is NodeMetricsPage::props() for Node/Metrics.
func Metrics(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	return renderPage(c, node, "Node/Metrics", node.Name+" > Metrics | Coolify", inertia.P(
		"canUpdate", admin(c, node.TeamID),
		"metricsEnabled", nodesetup.MetricsEnabled(node),
		"urls", inertia.P(
			"toggle", c.Path("node.metrics.toggle", "node_uuid", node.UUID),
			"data", c.Path("node.metrics.data", "node_uuid", node.UUID),
		),
	))
}

// MetricsToggle is NodeMetricsPage::toggle().
func MetricsToggle(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	if err := requireAdmin(c, node); err != nil {
		return nil, err
	}
	enabled := !nodesetup.MetricsEnabled(node)
	if err := nodeadmin.ConfigureMetrics(c, c.Acting(), node, enabled); err != nil {
		return nodeActionError(c, err)
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		current, err := models.Lock[models.Node](u.Ctx, node.ID)
		if err != nil {
			return err
		}
		if current == nil {
			return webauth.Missing("Node")
		}
		settings, _ := current.Settings.Decode().(*apiwrite.Map)
		if settings == nil {
			settings = apiwrite.M()
		}
		settings.Set("is_metrics_enabled", enabled)
		return models.Update(u.Ctx, current, apiwrite.M("settings", settings))
	})
	if err != nil {
		return nodeActionError(c, err)
	}
	text := "Metrics enabled. Starting Sentinel."
	if !enabled {
		text = "Metrics disabled. Restarting Sentinel."
	}
	return actionAnswer(c, true, successToast(text))
}

// MetricsData is NodeMetricsPage::data().
func MetricsData(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("interval", "required", "integer", "in:5,10,30,60,720,10080,43200")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	minutes := int(apiwrite.Int(in.Get("interval")))
	if !nodesetup.MetricsEnabled(node) {
		return c.JSON(422, inertia.P("message", "Metrics are disabled on this server."))
	}
	seconds := int64(5)
	if minutes > 60 {
		seconds = 60
	}
	key := fmt.Sprintf("metrics-poll:%d:node:%s:%d", c.User.ID, node.UUID, minutes)
	allowed, wait, err := c.Limit(key, 1, seconds-1)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return c.JSON(200, inertia.P("throttled", true, "retryAfter", max(1, wait)))
	}
	metrics, err := nodeadmin.LoadMetrics(c, c.Acting(), node, minutes, c.App.Now().UTC())
	if err != nil {
		if refusal, ok := errors.AsType[nodeadmin.Refusal](err); ok {
			return c.JSON(422, inertia.P("message", phpvalue.EscapeHTML(string(refusal))))
		}
		return nil, err
	}
	return c.JSON(200, inertia.P(
		"cpuSeries", metrics.CPU,
		"memorySeries", metrics.Memory,
		"diskSeries", metrics.Disk,
		"loadSeries", metrics.Load,
		"networkRxSeries", metrics.Rx,
		"networkTxSeries", metrics.Tx,
	))
}
