package mcp

import "app/internal/phpvalue"

// overviewResource is InfrastructureOverviewResource.
func overviewResource(c *call) (*response, error) {
	if denied, err := c.ensureAbility("read"); denied != nil || err != nil {
		return denied, err
	}
	data, err := c.overview()
	if err != nil {
		return nil, err
	}
	counts := data.Child("counts")
	return pretty(m("coolify_version", data.Get("coolify_version"), "servers", data.Get("servers"), "projects", data.Get("projects"),
		"counts", m("servers", counts.Get("servers"), "projects", counts.Get("projects"))))
}

// applicationResource is ApplicationResource.
func applicationResource(c *call) (*response, error) {
	if denied, err := c.ensureAbility("read"); denied != nil || err != nil {
		return denied, err
	}
	uuid := c.args.Get("uuid").(string)
	app, err := c.find("application", uuid)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, &rpcError{code: invalidParams, message: "Application [" + uuid + "] not found."}
	}
	more, err := c.one("SELECT git_branch,build_pack FROM applications WHERE id=$1", app.id)
	if err != nil {
		return nil, err
	}
	return pretty(m("uuid", app.uuid, "name", phpvalue.Nullable(app.name), "status", app.state(), "fqdn", phpvalue.Nullable(app.fqdn), "git_repository", phpvalue.Nullable(app.repository),
		"git_branch", more.Get("git_branch"), "build_pack", more.Get("build_pack"), "project_uuid", app.projectUUID, "project_name", app.projectName,
		"environment_uuid", app.environmentUUID, "environment_name", app.environmentName))
}

func pretty(payload fields) (*response, error) {
	text, err := encodePretty(payload)
	return &response{text: text}, err
}
