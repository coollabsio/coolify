package clusterapps

import (
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
)

func (p *page) healthcheck() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	values := workload.HealthCheckValues(p.workload, update)
	action := func(name string) string { return p.link("project.cluster-application.healthcheck." + name) }
	return inertia.P("canUpdate", update, "healthcheckSource", "Dockerfile", "form", values,
		"urls", inertia.P("save", action("save"), "toggle", action("toggle"))), nil
}

func healthToasts(p *page, errs *apiwrite.Errors) (*webauth.Response, error) {
	fields := inertia.P()
	for field, message := range fieldErrors(errs) {
		fields = append(fields, inertia.Prop{Name: field, Value: message})
	}
	return resources.Toasts(p.Context, inertia.P("fieldErrors", fields),
		resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(errs.Summary())})
}

func saveHealth(p *page, toggle bool) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	in := p.Form()
	values, errs := workload.ValidateHealthCheck(in)
	if errs.Any() {
		return healthToasts(p, errs)
	}
	wasEnabled := in.Boolean("healthCheckEnabled", false)
	if toggle {
		values.Set("healthCheckEnabled", !wasEnabled)
	}
	if err := workload.SaveHealthCheck(p.unit, p.workload.ID, values); err != nil {
		return nil, err
	}
	if toggle {
		if !wasEnabled && p.workload.DesiredState == "running" {
			return resources.Toasts(p.Context, nil, resources.Toast{Type: "info", Title: "Info", Text: "Healthcheck has been enabled. A restart is required to apply the new settings."})
		}
		word := "enabled"
		if wasEnabled {
			word = "disabled"
		}
		return resources.Toasts(p.Context, nil, resources.Toast{Type: "success", Title: "Success", Text: "Healthcheck " + word + "."})
	}
	return resources.Toasts(p.Context, nil, resources.Toast{Type: "success", Title: "Success", Text: "Healthcheck updated."})
}

var SaveHealthCheck = opened(func(p *page) (*webauth.Response, error) { return saveHealth(p, false) })
var ToggleHealthCheck = opened(func(p *page) (*webauth.Response, error) { return saveHealth(p, true) })
