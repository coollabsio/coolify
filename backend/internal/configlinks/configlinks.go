// Package configlinks ports ConfigLinks: it creates, suspends and resumes the coolify.json link of an environment, and
// approves, retries and releases its revisions.
package configlinks

import (
	"app/internal/apiwrite"
	"app/internal/projectconfig"
	"app/models"
)

// Create is ConfigLinks::create(): it saves the link of an environment that the names of data select.
func Create(c *apiwrite.Call, in apiwrite.Input) (*models.EnvironmentConfigLink, error) {
	if !c.P.Allows("write", "", "", "") {
		return nil, apiwrite.FailMessage(403, "Linking coolify.json needs write access to the whole team.")
	}
	environment, err := findOrCreateEnvironment(c, in.Text("project"), in.Text("environment"))
	if err != nil {
		return nil, err
	}
	if linked, err := models.Exists[models.EnvironmentConfigLink](c.Ctx, "environment_id=$1", environment.ID); err != nil {
		return nil, err
	} else if linked {
		return nil, apiwrite.FailMessage(409, "This environment already has a coolify.json link.")
	}
	attributes := apiwrite.M("environment_id", environment.ID, "mode", in.Get("mode"), "auto_apply", in.Boolean("auto_apply", true), "created_by", c.P.UserID)
	place := projectconfig.Placement
	if in.Get("mode") == "git" {
		place = projectconfig.GitAttributes
	}
	more, err := place(c, in)
	if err != nil {
		return nil, err
	}
	for _, key := range more.Keys() {
		attributes.Set(key, more.Get(key))
	}
	return models.Create[models.EnvironmentConfigLink](c.Ctx, attributes)
}

// The caller has write access to the whole team, so it can create both.
func findOrCreateEnvironment(c *apiwrite.Call, projectName, name string) (*models.Environment, error) {
	project, err := models.First[models.Project](c.Ctx, "id", "team_id=$1 AND name=$2", c.P.TeamID, projectName)
	if err != nil {
		return nil, err
	}
	if project == nil {
		if project, err = models.Create[models.Project](c.Ctx, apiwrite.M("name", projectName, "team_id", c.P.TeamID)); err != nil {
			return nil, err
		}
	}
	environment, err := models.First[models.Environment](c.Ctx, "id", "project_id=$1 AND name=$2", project.ID, name)
	if err != nil || environment != nil {
		return environment, err
	}
	return models.Create[models.Environment](c.Ctx, apiwrite.M("name", name, "project_id", project.ID))
}

// Suspend is ConfigLinks::suspend().
func Suspend(c *apiwrite.Call, link *projectconfig.Link) error {
	if err := models.Update(c.Ctx, link.EnvironmentConfigLink, apiwrite.M("suspended_at", c.Now(), "suspended_by", c.P.UserID)); err != nil {
		return err
	}
	return link.Audit(c.Unit, "suspended", c.P.UserID)
}

// Resume is ConfigLinks::resume() with a confirmation. The new revision is nil without a file.
func Resume(c *apiwrite.Call, link *projectconfig.Link) (*models.EnvironmentConfigRevision, error) {
	raw, found, err := link.LatestFile(c.Unit)
	if err != nil {
		return nil, err
	}
	if err := models.Update(c.Ctx, link.EnvironmentConfigLink, apiwrite.M("suspended_at", nil, "suspended_by", nil)); err != nil {
		return nil, err
	}
	if err := link.Audit(c.Unit, "resumed", c.P.UserID); err != nil || !found {
		return nil, err
	}
	commit, err := link.LatestCommit(c.Unit)
	if err != nil {
		return nil, err
	}
	return Record(c, link, projectconfig.File{Raw: raw, Trigger: "retry", Commit: commit})
}

// ChangeServer is ConfigLinks::changeServer().
func ChangeServer(c *apiwrite.Call, link *projectconfig.Link, in apiwrite.Input) error {
	place, err := serverAttributes(c, in)
	if err != nil {
		return err
	}
	if err := models.Update(c.Ctx, link.EnvironmentConfigLink, place); err != nil {
		return err
	}
	if err := link.Audit(c.Unit, "server_changed", c.P.UserID, "server_uuid", in.Text("server_uuid")); err != nil {
		return err
	}
	if link.IsGit() {
		link.QueuePlan(c.Unit, "link")
		return nil
	}
	raw, found, err := link.LatestFile(c.Unit)
	if err != nil || !found {
		return err
	}
	revision, err := projectconfig.ForActor(c, link).Record(projectconfig.File{Raw: raw, Trigger: "retry"})
	if err != nil {
		return err
	}
	if err := projectconfig.SupersedeOlder(c.Unit, revision); err != nil {
		return err
	}
	return link.Settle(c.Unit, revision)
}

// serverAttributes put a link on another server. Like PHP, the link loses its destination, and a destination in the
// request is only checked.
func serverAttributes(c *apiwrite.Call, in apiwrite.Input) (*apiwrite.Map, error) {
	place, err := projectconfig.Placement(c, in)
	if err != nil {
		return nil, err
	}
	return apiwrite.M("destination_type", nil, "destination_id", nil, "read_server_id", place.Get("read_server_id")), nil
}

// PlaceOn gives the link another server, without a save.
func PlaceOn(c *apiwrite.Call, link *projectconfig.Link, in apiwrite.Input) error {
	place, err := serverAttributes(c, in)
	if err != nil {
		return err
	}
	rec, err := models.Record(c.Ctx, link.EnvironmentConfigLink)
	if err != nil {
		return err
	}
	if err := rec.Fill(place); err != nil {
		return err
	}
	link.EnvironmentConfigLink, err = models.Of[models.EnvironmentConfigLink](rec)
	return err
}
