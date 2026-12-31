package clusterapps

import (
	"errors"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

func (p *page) portsView() (inertia.Props, error) {
	view, err := workload.PublishedPortsView(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	ports := []inertia.Props{}
	for _, port := range view.Ports {
		ports = append(ports, inertia.P("uuid", port.UUID, "label", port.Label, "protocol", port.Protocol,
			"hostPort", port.Host, "containerPort", port.Container, "sources", port.Sources))
	}
	servers := []inertia.Props{}
	if len(ports) > 0 {
		for _, server := range view.Servers {
			servers = append(servers, inertia.P("name", server.Name, "ip", server.IP, "runsApplication", server.RunsApplication))
		}
	}
	var outbound any
	if p.workload.PreviewOfID == nil {
		outbound = inertia.P("enabled", p.workload.IsOutboundEnabled, "blockingSupported", view.Outbound)
	}
	label := "application"
	if workload.IsDatabase(p.workload) {
		label = "database"
	}
	action := func(name string) string { return p.link("project.cluster-application.ports." + name) }
	return inertia.P("label", label, "supported", view.Supported, "ports", ports, "servers", servers, "outbound", outbound,
		"urls", inertia.P("publish", action("publish"), "remove", action("remove"), "outbound", action("outbound"))), nil
}

var portFields = map[string]string{
	"protocol": "newPortProtocol", "container_port": "newPortContainerPort", "host_port": "newPortHostPort", "source_cidrs": "newPortSources",
}

// PublishPort is ClusterPortsSection::publish().
var PublishPort = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil,
		apiwrite.F("newPortProtocol", "nullable|string"), apiwrite.F("newPortContainerPort", "nullable|string"),
		apiwrite.F("newPortHostPort", "nullable|string"), apiwrite.F("newPortSources", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	port, err := workload.PublishPort(p.unit, p.workload.ID, in.Get("newPortProtocol"), in.Get("newPortContainerPort"),
		in.Get("newPortHostPort"), in.Get("newPortSources"), p.access)
	if err != nil {
		return nil, mappedErrors(err, portFields, "newPortHostPort")
	}
	spec := workload.PortSpec{Protocol: port.Protocol, Host: port.HostPort, Container: port.ContainerPort}
	return resources.Success(p.Context, "Port "+workload.PortLabel(spec)+" published. The servers of the cluster open it without a redeploy.")
})

// RemovePort is ClusterPortsSection::remove().
var RemovePort = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("uuid", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	port, err := models.First[models.NodePublishedPort](p.unit.Ctx, "", "node_workload_id=$1 AND uuid=$2", p.workload.ID, in.Text("uuid"))
	if err != nil {
		return nil, err
	}
	if port == nil {
		return nil, webauth.Missing("NodePublishedPort")
	}
	if err := workload.RemovePort(p.unit, port); err != nil {
		return nil, mappedErrors(err, nil, "")
	}
	return resources.Success(p.Context, "Port removed. The servers of the cluster close it without a redeploy.")
})

// SaveOutbound is ClusterPortsSection::saveOutbound().
var SaveOutbound = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("enabled", "required|boolean")); errs.Any() {
		return saveSettingError(p, webauth.Errors(errs))
	}
	if err := workload.SaveOutbound(p.unit, p.workload.ID, in.Boolean("enabled", false)); err != nil {
		if mapped := mappedErrors(err, map[string]string{"is_outbound_enabled": "enabled"}, "enabled"); mapped != err {
			return saveSettingError(p, mapped)
		}
		var refusal *workload.Refusal
		if errors.As(err, &refusal) {
			return saveSettingError(p, refusal)
		}
		return nil, err
	}
	return resources.Success(p.Context, "Outbound traffic setting saved. The cluster firewall applies it in a few seconds.")
})

func saveSettingError(p *page, err error) (*webauth.Response, error) {
	var invalid *webauth.Invalid
	if errors.As(err, &invalid) {
		return resources.Toasts(p.Context, inertia.P("failed", true), resources.Toast{Type: "error", Title: "Error", Text: invalid.Summary()})
	}
	return resources.Toasts(p.Context, inertia.P("failed", true), resources.Toast{Type: "error", Title: "Error", Text: err.Error()})
}
