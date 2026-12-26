package deployments

import (
	"fmt"
	"regexp"
	"time"

	"app/handlers/web/support"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(webresource.Section{Routes: []string{"project.application.rollback"}, Component: "Rollback", Props: rollbackProps})
	webresource.AddAction(support.OnlyApplication, "rollback.images", webresource.Action("view", RollbackImages))
	webresource.AddAction(support.OnlyApplication, "rollback.settings", webresource.Action("update", SaveRetention))
	webresource.AddAction(support.OnlyApplication, "rollback.deploy", webresource.Action("deploy", DeployRollback))
}

func rollbackProps(p *webresource.Page) (inertia.Props, error) {
	app := support.Of(p)
	update, err := app.Can("update")
	if err != nil {
		return nil, err
	}
	settings, err := app.Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	keep := int64(2)
	if settings.Raw("docker_images_to_keep") != nil {
		keep = apiwrite.Int(settings.Raw("docker_images_to_keep"))
	}
	disabled := false
	server, err := app.Server(p.Unit)
	if err != nil {
		return nil, err
	}
	if server != nil {
		own, err := webplace.First(p.Unit, "server_setting", "id", "server_id=$1", server.ID())
		if err != nil {
			return nil, err
		}
		disabled = own != nil && apiwrite.Bool(own.Raw("disable_application_image_retention"))
	}
	return inertia.P("canView", app.Allows("read"), "canUpdate", update, "canDeploy", app.Allows("deploy"), "dockerImagesToKeep", keep, "serverRetentionDisabled", disabled,
		"urls", inertia.P("images", p.Link("rollback.images"), "settings", p.Link("rollback.settings"), "rollback", p.Link("rollback.deploy"))), nil
}

var rollbackTag = regexp.MustCompile(`(?i)^[0-9a-f]{7,128}\n?$`)
var pullRequestTag = regexp.MustCompile(`^pr-[0-9]+\n?$`)

func RollbackImages(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("showToast", "boolean"))
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	_, images, err := application.RollbackImages(p.Unit, p.Record)
	if err != nil {
		if text, ok := support.Shown(err); ok {
			return support.Answer(p.Context, inertia.P("images", rows), support.Failure(support.E(text)))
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
	var toasts []support.Toast
	if in.Boolean("showToast", false) {
		toasts = append(toasts, support.Success("Images loaded."))
	}
	return support.Answer(p.Context, inertia.P("images", rows), toasts...)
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

func SaveRetention(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("dockerImagesToKeep", "required|integer|min:0|max:100"))
	if err != nil {
		return nil, err
	}
	app := support.Of(p)
	settings, err := app.Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	if err := settings.Set("docker_images_to_keep", apiwrite.Int(in.Get("dockerImagesToKeep"))); err != nil {
		return nil, err
	}
	if err := support.SaveSettings(p.Unit, app, settings); err != nil {
		return nil, err
	}
	return support.Answer(p.Context, inertia.P("saved", true), support.Success("Settings saved."))
}

func DeployRollback(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("commit", "required|string"))
	if err != nil {
		return nil, err
	}
	commit, err := deployqueue.GitRef(in.Text("commit"), "rollback commit")
	if err != nil {
		return support.Answer(p.Context, nil, support.Failure(support.E(err.Error())))
	}
	allowed, err := application.AllowsRollbackTo(p.Unit, p.Record, commit)
	if err != nil {
		return toastOf(p.Context, err)
	}
	if !allowed {
		return support.Answer(p.Context, nil, support.Toast{Type: "error", Title: "Rollback did not start.", Text: "The commit is not a rollback image or a successful deployment of this application."})
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	result, err := deployqueue.Queue(p.Unit, deployqueue.Request{Application: p.Record, UUID: uuid, Commit: commit, Rollback: true})
	if err != nil {
		return toastOf(p.Context, err)
	}
	if result.Status == deployqueue.StatusFull {
		return support.Answer(p.Context, nil, support.Toast{Type: "error", Title: "Deployment queue full", Text: support.E(result.Message)})
	}
	return p.JSON(200, inertia.P("redirect", support.DeploymentURL(p.Context, support.Of(p), uuid)))
}
