package deployments

import (
	"encoding/base64"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/models"
)

// Scaling is the section with the servers, the replicas and the load balancer of an application.
var Scaling = resources.Section{Component: "Scaling", Props: scalingProps}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func scalingProps(p *resources.Page) (inertia.Props, error) {
	servers, err := serversProps(p)
	if err != nil {
		return nil, err
	}
	app, err := application.Open(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	volumes, err := models.Exists[models.LocalPersistentVolume](p.Unit.Ctx, "resource_id=$1 AND resource_type=$2", p.Record.ID(), p.Record.Model.Class)
	if err != nil {
		return nil, err
	}
	replicas, err := app.ReplicasUnavailable()
	if err != nil {
		return nil, err
	}
	balancer, err := app.BalancerUnavailable()
	if err != nil {
		return nil, err
	}
	current, maxAge := app.Text("load_balancer_strategy"), app.Text("sticky_session_max_age")
	strategies := []inertia.Props{}
	for _, strategy := range application.Strategies {
		reason, description := app.StrategyUnavailable(strategy.Value), strategy.Description
		if reason != "" {
			description = reason
		}
		strategies = append(strategies, inertia.P("value", strategy.Value, "label", strategy.Label, "description", description, "disabled", reason != "" && strategy.Value != current))
	}
	durations, known := []inertia.Props{}, false
	for _, choice := range [][2]string{{"", "Browser session"}, {"3600", "1 hour"}, {"86400", "1 day"}, {"2592000", "30 days"}} {
		known = known || choice[0] == maxAge
		durations = append(durations, inertia.P("value", choice[0], "label", choice[1]))
	}
	if !known {
		durations = append(durations, inertia.P("value", maxAge, "label", maxAge+" seconds"))
	}
	count := apiwrite.Int(app.Get("replicas"))
	return inertia.P("servers", servers, "scaling", inertia.P(
		"canUpdate", update, "isCompose", app.Text("build_pack") == "dockercompose", "replicas", count, "maxReplicas", 20, "hasPersistentStorages", volumes, "clientIpStrategy", "client_ip",
		"form", inertia.P("replicas", count, "loadBalancerStrategy", current, "isStickySessionEnabled", apiwrite.Bool(app.Get("is_sticky_session_enabled")),
			"stickySessionCookieName", app.Text("sticky_session_cookie_name"), "stickySessionMaxAge", maxAge),
		"unavailableReason", orNull(replicas), "loadBalancerUnavailableReason", orNull(balancer), "strategies", strategies, "stickySessionDurations", durations,
		"supportsStickySessionMaxAge", app.SupportsStickyMaxAge(), "url", p.Link("scaling.save"))), nil
}

func SaveScaling(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("loadBalancerStrategy", "required|in:round_robin,least_connections,least_time,client_ip"),
		apiwrite.F("isStickySessionEnabled", "required|boolean"), apiwrite.F("stickySessionCookieName", "nullable|string"))
	if err != nil {
		return nil, err
	}
	strategy, sticky := in.Text("loadBalancerStrategy"), in.Boolean("isStickySessionEnabled", false)
	cookie := p.Record.Text("sticky_session_cookie_name")
	// Another state hides the field, so its value must not block a save.
	if apiwrite.Int(in.Get("replicas")) > 1 && sticky && strategy != "client_ip" {
		cookie = in.Text("stickySessionCookieName")
	}
	form := apiwrite.Input{Map: apiwrite.M("replicas", in.Get("replicas"), "stickySessionCookieName", cookie, "stickySessionMaxAge", in.Get("stickySessionMaxAge"))}
	if errs := form.Validate(apiwrite.Messages{"stickySessionCookieName.max": "Use at most 64 characters.", "stickySessionCookieName.regex": "Use lowercase letters, digits, - and _, and start with a letter."},
		apiwrite.F("replicas", "required|integer|min:1|max:20"), apiwrite.F("stickySessionCookieName", "required|max:64", `regex:/^[a-z][a-z0-9_-]{0,63}$/`),
		apiwrite.F("stickySessionMaxAge", "nullable|integer|min:60|max:31536000")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	app, err := application.Open(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	replicas := apiwrite.Int(form.Get("replicas"))
	if replicas > 1 {
		if reason, err := app.ReplicasUnavailable(); err != nil {
			return nil, err
		} else if reason != "" {
			return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: "Failed to save replicas.", Text: resources.E(reason)})
		}
	}
	if strategy != app.Text("load_balancer_strategy") {
		if reason := app.StrategyUnavailable(strategy); reason != "" {
			return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: "Failed to save the load balancer.", Text: resources.E(reason)})
		}
	}
	var maxAge any
	if form.Filled("stickySessionMaxAge") {
		maxAge = apiwrite.Int(form.Get("stickySessionMaxAge"))
	}
	for _, field := range []struct {
		name  string
		value any
	}{{"replicas", replicas}, {"load_balancer_strategy", strategy}, {"is_sticky_session_enabled", sticky}, {"sticky_session_cookie_name", cookie}, {"sticky_session_max_age", maxAge}} {
		if err := p.Record.Set(field.name, field.value); err != nil {
			return nil, err
		}
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	if apiwrite.Bool(app.Settings.Get("is_container_label_readonly_enabled")) {
		labels, err := app.Labels()
		if err != nil {
			return nil, err
		}
		if err := p.Record.Set("custom_labels", base64.StdEncoding.EncodeToString([]byte(labels))); err != nil {
			return nil, err
		}
		if err := p.Unit.Save(p.Record); err != nil {
			return nil, err
		}
	}
	return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "success", Title: "Scaling updated.", Text: "Redeploy to apply the change."})
}
