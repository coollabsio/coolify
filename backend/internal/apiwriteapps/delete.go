// Package apiwriteapps ports the write actions of ApplicationsController and
// StaticSiteArchivesController that create, change and delete applications.
package apiwriteapps

import (
	"app/internal/apiwrite"
	_ "app/internal/application" // the model events of an application
	"app/internal/handoff"
)

// Delete is delete_by_uuid(). It hides the application at once, and
// DeleteResourceJob removes the containers, volumes and rows.
func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	app, err := c.Find("application", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("delete", app); err != nil {
		return nil, err
	}
	if err := c.Delete(app.Record); err != nil {
		return nil, err
	}
	c.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{
		"resource":                handoff.Model("Application", app.ID()),
		"deleteVolumes":           in.Boolean("delete_volumes", true),
		"deleteConnectedNetworks": in.Boolean("delete_connected_networks", true),
		"deleteConfigurations":    in.Boolean("delete_configurations", true),
		"dockerCleanup":           in.Boolean("docker_cleanup", true),
		"deleteBackups":           in.Boolean("delete_backups", false),
	}})
	if err := audit(c, "deleted", app.Record); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Application deletion request queued.")
}

// audit is auditLog("api.application.<event>") with the fields that every event has.
func audit(c *apiwrite.Call, event string, app *apiwrite.Record, more ...any) error {
	return c.Audit("api.application."+event, apiwrite.M(append([]any{
		"team_id", c.P.TeamID, "application_uuid", app.UUID(), "application_name", app.Get("name"),
	}, more...)...))
}
