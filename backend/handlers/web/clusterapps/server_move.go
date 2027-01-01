package clusterapps

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodemove"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"

	"app/handlers/web/resources"
)

// serverMove is ClusterResourceLayout::moveProps(): the dialog "Move to another server", or nil when the workload cannot move.
func (p *page) serverMove(source, target string) (any, error) {
	options, err := nodemove.FindOptions(p.unit, p.workload, source, target, p.access)
	if err != nil || options == nil {
		return nil, err
	}
	sources, targets := []inertia.Props{}, []inertia.Props{}
	for _, node := range options.Sources {
		sources = append(sources, inertia.P("value", node.UUID, "label", node.Name))
	}
	for _, option := range options.Targets {
		description := orNull(option.Mismatch)
		if description == nil {
			description = orNull(workload.Architecture(option.Node))
		}
		targets = append(targets, inertia.P("value", option.Node.UUID, "label", option.Node.Name, "description", description, "disabled", option.Mismatch != ""))
	}
	var recovery, image any
	if options.Offline != nil {
		recovery = inertia.P("source", options.Offline.Name, "error", orNull(options.Blocked))
	}
	if options.LocalImage {
		image = inertia.P("error", orNull(options.ImageBlocked))
	}
	return inertia.P("sources", sources, "targets", targets, "recovery", recovery, "group", options.Group, "image", image), nil
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// mayMove answers 403 without the levels that show the dialog.
func (p *page) mayMove() error {
	if err := p.need(clusternode.Deploy); err != nil {
		return err
	}
	return p.need(clusternode.Write)
}

func moveOptions(p *page) (*webauth.Response, error) {
	if err := p.mayMove(); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("moveSource", "nullable|string"), apiwrite.F("moveTarget", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	move, err := p.serverMove(in.Text("moveSource"), in.Text("moveTarget"))
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("move", move))
}

// moveToServer queues the move and opens its deployment.
func moveToServer(c *webauth.Context) (*webauth.Response, error) {
	var loaded *page
	var acting *apiwrite.Service
	var from, to *models.Node
	err := c.Write(func(u *apiwrite.Unit) error {
		p, err := open(c, u, c.Params["uuid"])
		if err != nil {
			return err
		}
		if err := p.mayMove(); err != nil {
			return err
		}
		in := c.Form()
		if errs := in.Validate(nil, apiwrite.F("moveSource", "required|string"), apiwrite.F("moveTarget", "required|string")); errs.Any() {
			return webauth.Errors(errs)
		}
		loaded, acting = p, (&apiwrite.Call{Unit: u}).Acting()
		from, to, err = nodemove.ByUUID(u.Ctx, p.workload, in.Text("moveSource"), in.Text("moveTarget"), p.access)
		return err
	})
	var result *nodemove.Result
	if err == nil {
		result, err = nodemove.Create(c, acting, nodemove.Request{WorkloadID: loaded.workload.ID, SourceID: &from.ID, TargetID: &to.ID,
			RequesterID: &c.User.ID, KeepVolumes: true})
	}
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return resources.Toasts(c, nil, resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(refusal.Message)})
	}
	if err != nil {
		return nil, err
	}
	return resources.Toasts(c, inertia.P("redirect", loaded.link(deploymentRoute, "deployment_uuid", result.Operation.UUID)))
}
