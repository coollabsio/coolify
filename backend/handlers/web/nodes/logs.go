package nodes

import (
	"maps"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

var levelFilters = []struct{ value, label string }{
	{"all", "All levels"}, {"warn", "Warnings and errors"}, {"error", "Errors only"},
}

var logLimits = []int{50, 100, 200, 500}

func optionsOf(values []string, labels func(string) string) []inertia.Props {
	out := make([]inertia.Props, 0, len(values))
	for _, value := range values {
		out = append(out, inertia.P("value", value, "label", labels(value)))
	}
	return out
}

// Logs is NodeLogsPage::props() for Node/Logs.
func Logs(c *webauth.Context) (*webauth.Response, error) {
	node, err := pageNode(c)
	if err != nil {
		return nil, err
	}
	if err := requireAdmin(c, node); err != nil {
		return nil, err
	}
	sources := optionsOf(nodeadmin.Sources, nodeadmin.SourceLabel)
	levels := []inertia.Props{}
	for _, level := range levelFilters {
		levels = append(levels, inertia.P("value", level.value, "label", level.label))
	}
	limits := []inertia.Props{}
	for _, limit := range logLimits {
		limits = append(limits, inertia.P("value", limit, "label", strconv.Itoa(limit)+" events"))
	}
	initial := inertia.P("source", "sentinel", "limit", nodeadmin.DefaultLogLimit,
		"logs", inertia.Lazy(func() (any, error) {
			return nodeadmin.ReadServiceLogs(c, c.Acting(), node, "sentinel", nodeadmin.DefaultLogLimit), nil
		}))
	return renderPage(c, node, "Node/Logs", "Logs | "+phpvalue.Shorten(node.Name, 24)+" | Coolify", inertia.P(
		"sources", sources,
		"levels", levels,
		"limits", limits,
		"initial", initial,
		"eventsUrl", c.Path("node.logs.events", "node_uuid", node.UUID),
	))
}

// LogsEvents is NodeLogsPage::events().
func LogsEvents(c *webauth.Context) (*webauth.Response, error) {
	node, err := actionNode(c)
	if err != nil {
		return nil, err
	}
	if err := requireAdmin(c, node); err != nil {
		return nil, err
	}
	in := c.Form()
	rules := []apiwrite.FieldRules{
		apiwrite.F("source", "required", "string", "in:sentinel,corrosion,discovery_dns,journal"),
		apiwrite.F("limit", "required", "integer", "in:50,100,200,500"),
	}
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	result := nodeadmin.ReadServiceLogs(c, c.Acting(), node, in.Text("source"), int(apiwrite.Int(in.Get("limit"))))
	return c.JSON(200, inertia.P(
		"events", logEventsProps(result.Events),
		"transport", result.Transport,
		"truncated", result.Truncated,
		"loadError", result.LoadError,
	))
}

func logEventsProps(events []nodeadmin.LogEvent) []inertia.Props {
	out := make([]inertia.Props, 0, len(events))
	for _, event := range events {
		fields := inertia.Props{}
		for _, name := range slices.Sorted(maps.Keys(event.Fields)) {
			fields = append(fields, inertia.Prop{Name: name, Value: event.Fields[name]})
		}
		out = append(out, inertia.P(
			"timestamp_unix_ms", event.TimestampUnixMs,
			"level", event.Level,
			"component", event.Component,
			"message", event.Message,
			"fields", fields,
		))
	}
	return out
}
