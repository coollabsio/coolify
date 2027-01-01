package deployments

import (
	"fmt"
	"regexp"
	"time"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// Rollback is the section with the images that an application can go back to.
var Rollback = resources.Section{Component: "Rollback", Props: rollbackProps}

func rollbackProps(p *resources.Page) (inertia.Props, error) {
	app := resourcepage.Of(p)
	update, err := app.Can("update")
	if err != nil {
		return nil, err
	}
	settings, err := app.Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	disabled := false
	server, err := app.Server(p.Unit)
	if err != nil {
		return nil, err
	}
	if server != nil {
		own, err := models.First[models.ServerSetting](p.Unit.Ctx, "id", "server_id=$1", server.ID)
		if err != nil {
			return nil, err
		}
		disabled = own != nil && own.DisableApplicationImageRetention
	}
	return inertia.P("canView", app.Allows("read"), "canUpdate", update, "canDeploy", app.Allows("deploy"), "dockerImagesToKeep", settings.DockerImagesToKeep, "serverRetentionDisabled", disabled,
		"urls", inertia.P("images", p.Link("rollback.images"), "settings", p.Link("rollback.settings"), "rollback", p.Link("rollback.deploy"))), nil
}

var rollbackTag = regexp.MustCompile(`(?i)^[0-9a-f]{7,128}\n?$`)
var pullRequestTag = regexp.MustCompile(`^pr-[0-9]+\n?$`)

func RollbackImages(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("showToast", "boolean"))
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	_, images, err := application.RollbackImages(p.Unit, app)
	if err != nil {
		if text, ok := resourcepage.Shown(err); ok {
			return resourcepage.Answer(p.Context, inertia.P("images", rows), resourcepage.Failure(phpvalue.EscapeHTML(text)))
		}
		return nil, err
	}
	now := p.Unit.Now()
	for _, item := range images {
		image := item.(*apiwrite.Map)
		tag, date := apiwrite.String(image.Get("tag")), image.Get("created_at")
		created := now
		if text := apiwrite.String(date); text != "" {
			var ok bool
			if created, ok = dockerTime(text); !ok {
				return nil, fmt.Errorf("the time %q of an image is not valid", text)
			}
		}
		rows = append(rows, inertia.P("tag", tag, "date", date, "ago", phptime.Ago(created, now), "isCurrent", image.Get("is_current"),
			"isRollbackable", rollbackTag.MatchString(tag) || pullRequestTag.MatchString(tag), "isRegistry", image.Get("source") == "registry"))
	}
	var toasts []resources.Toast
	if in.Boolean("showToast", false) {
		toasts = append(toasts, resourcepage.Success("Images loaded."))
	}
	return resourcepage.Answer(p.Context, inertia.P("images", rows), toasts...)
}

// dockerTime reads CreatedAt of docker images, for example "2026-05-01 10:00:00 +0200 CEST", or a time of the database.
func dockerTime(text string) (time.Time, bool) {
	if t, ok := phptime.Parse(text); ok {
		return t, true
	}
	const layout = "2006-01-02 15:04:05 -0700"
	if len(text) < len(layout) {
		return time.Time{}, false
	}
	t, err := time.Parse(layout, text[:len(layout)])
	return t.UTC(), err == nil
}

func SaveRetention(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("dockerImagesToKeep", "required|integer|min:0|max:100"))
	if err != nil {
		return nil, err
	}
	app := resourcepage.Of(p)
	settings, err := app.Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	if err := resourcepage.SaveSettings(p.Unit, app, settings, apiwrite.M("docker_images_to_keep", apiwrite.Int(in.Get("dockerImagesToKeep")))); err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Settings saved."))
}

func DeployRollback(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("commit", "required|string"))
	if err != nil {
		return nil, err
	}
	commit, err := deployqueue.GitRef(in.Text("commit"), "rollback commit")
	if err != nil {
		return resourcepage.Answer(p.Context, nil, resourcepage.Failure(phpvalue.EscapeHTML(err.Error())))
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	allowed, err := application.AllowsRollbackTo(p.Unit, app, commit)
	if err != nil {
		return toastOf(p.Context, err)
	}
	if !allowed {
		return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: "Rollback did not start.", Text: "The commit is not a rollback image or a successful deployment of this application."})
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	result, err := deployqueue.Queue(p.Unit, deployqueue.Request{Application: app, UUID: uuid, Commit: commit, Rollback: true})
	if err != nil {
		return toastOf(p.Context, err)
	}
	if result.Status == deployqueue.StatusFull {
		return resourcepage.Answer(p.Context, nil, resources.Toast{Type: "error", Title: "Deployment queue full", Text: phpvalue.EscapeHTML(result.Message)})
	}
	return p.JSON(200, inertia.P("redirect", resourcepage.DeploymentURL(p.Context, resourcepage.Of(p), uuid)))
}
