package webresource

import (
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/apiwritedatabases"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/webauth"
)

func init() {
	AddSection(Section{Routes: []string{"project.application.danger", "project.database.danger", "project.service.danger"}, Component: "Danger", Props: dangerProps})
	AddAction(Every, "danger.delete", Action("delete", deleteResource))
	AddAction(Every, "danger.flush", Action("", flush))
}

var flushable = []string{"standalone_redis", "standalone_keydb", "standalone_dragonfly"}

func dangerProps(p *Page) (inertia.Props, error) {
	host, err := p.destinationHost()
	if err != nil {
		return nil, err
	}
	label := "resource"
	if p.Type != "database" {
		label = p.Type
	}
	name := p.Record.Get("name")
	if name == nil {
		name = apiwrite.Headline(p.Type)
	}
	box := func(id, label string, checked bool, more ...any) inertia.Props {
		return append(inertia.P("id", id, "label", label, "checked", checked), inertia.P(more...)...)
	}
	return inertia.P(
		"label", label,
		"name", name,
		"serverUnreachable", host == nil || !host.Functional,
		"flushable", slices.Contains(flushable, p.Record.Model.Type),
		// Only DatabasePolicy has manage.
		"canManage", p.Type == "database" && p.Place.Allows("write"),
		"canDelete", p.Place.Allows("delete"),
		"checkboxes", []inertia.Props{
			box("delete_volumes", "Permanently delete all volumes associated with this resource.", true),
			box("delete_connected_networks", "Permanently delete all non-predefined networks associated with this resource.", true),
			box("delete_configurations", "Permanently delete all configuration files from the server.", true),
			box("docker_cleanup", "Run Docker Cleanup (remove unused images and builder cache).", true),
			box("delete_backups", "Permanently delete all database and storage backups of this resource, on the server and on S3.", false,
				"defaultWarning", "The database and storage backups of this resource stay on the server and on S3. Coolify no longer manages them, so you must delete them yourself."),
		},
		"urls", inertia.P("delete", p.Link("danger.delete"), "flush", p.Link("danger.flush"))), nil
}

// answerToast is the JSON of a confirmation dialog with a message. Text is HTML.
func answerToast(p *Page, t Toast) (*webauth.Response, error) {
	return p.JSON(http.StatusOK, inertia.P("toast", t.props()))
}

// model is the handoff reference of the resource.
func (p *Page) model() handoff.ModelRef {
	return handoff.Model(strings.TrimPrefix(p.Record.Model.Class, `App\Models\`), p.Record.ID())
}

func deleteResource(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("selectedActions", "present|array"), apiwrite.F("selectedActions.*", "string"))); err != nil {
		return nil, err
	}
	if err := p.EnsurePassword(p.Input.String("password")); err != nil {
		return nil, err
	}
	blocker, err := apiwritedatabases.DeleteBlocker(p.Unit, p.Record, p.TeamID)
	if err != nil {
		return nil, err
	}
	if blocker != "" {
		return answerToast(p, Toast{"error", "Error", E(blocker)})
	}
	selected, _ := in.Get("selectedActions").([]any)
	chosen := func(id string) bool { return slices.Contains(selected, any(id)) }
	if err := p.Unit.Delete(p.Record); err != nil {
		return nil, err
	}
	p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{
		"resource":                p.model(),
		"deleteVolumes":           chosen("delete_volumes"),
		"deleteConnectedNetworks": chosen("delete_connected_networks"),
		"deleteConfigurations":    chosen("delete_configurations"),
		"dockerCleanup":           chosen("docker_cleanup"),
		"deleteBackups":           chosen("delete_backups"),
	}})
	return p.JSON(http.StatusOK, inertia.P("redirect", p.Path("project.resource.index", "project_uuid", p.Project.UUID, "environment_uuid", p.Environment.UUID)))
}

func flush(p *Page) (*webauth.Response, error) {
	if !slices.Contains(flushable, p.Record.Model.Type) {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	if err := p.Authorize("manage"); err != nil {
		return nil, err
	}
	if err := p.EnsurePassword(p.Input.String("password")); err != nil {
		return nil, err
	}
	cli := "redis-cli"
	if p.Record.Model.Type == "standalone_keydb" {
		cli = "keydb-cli"
	}
	if p.Record.Model.Type == "standalone_dragonfly" && apiwrite.Bool(p.Record.Raw("enable_ssl")) {
		cli += " --tls --cacert /etc/dragonfly/certs/coolify-ca.crt --cert /etc/dragonfly/certs/server.crt --key /etc/dragonfly/certs/server.key"
	}
	output, err := p.Run("docker exec " + p.Record.UUID() + ` sh -c 'REDISCLI_AUTH="$REDIS_PASSWORD" ` + cli + ` FLUSHALL ASYNC'`)
	if err == nil && output != "OK" {
		if output == "" || output == "0" {
			output = "Failed to flush the database."
		}
		return answerToast(p, Toast{"error", "Error", E(output)})
	}
	if err != nil {
		return answerToast(p, Toast{"error", "Error", E(err.Error())})
	}
	if err := p.Unit.Audit("ui.database.flushed", apiwrite.M("team_id", p.TeamID, "database_uuid", p.Record.UUID(), "database_name", p.Record.Get("name"))); err != nil {
		return nil, err
	}
	return answerToast(p, Toast{"success", "Success", "Database flushed."})
}

// Run is instant_remote_process() on the server of the resource.
func (p *Page) Run(commands ...string) (string, error) {
	host, err := p.Host()
	if err != nil {
		return "", err
	}
	server, err := remote.LoadServer(p.Unit.Ctx, p.Unit.Tx, host.ID)
	if err != nil {
		return "", err
	}
	output, err := p.Unit.Remote.Run(p.Unit.Ctx, server, commands, remote.Opts{})
	return output.Text, err
}
