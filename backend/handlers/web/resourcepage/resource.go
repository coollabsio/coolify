package resourcepage

import (
	"errors"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

// Resource is the application, service or database of a request, with the fields of its place and its record.
type Resource struct {
	*webplace.Place
	*apiwrite.Record
	Page *resources.Page
}

func Of(p *resources.Page) *Resource { return &Resource{p.Place, p.Record, p} }

// ByUUID finds the resource of a poll or an action of an open page in every team of the user.
func ByUUID(c *webauth.Context, u *apiwrite.Unit, kind, uuid string) (*Resource, error) {
	p, err := resources.OpenUUID(c, u, kind, uuid)
	if err != nil {
		return nil, err
	}
	return Of(p), nil
}

// AuthorizeAll checks each ability in turn.
func (r *Resource) AuthorizeAll(abilities ...string) error {
	for _, ability := range abilities {
		if err := r.Authorize(ability); err != nil {
			return err
		}
	}
	return nil
}

// Settings are the application settings.
func (r *Resource) Settings(u *apiwrite.Unit) (*models.ApplicationSetting, error) {
	settings, err := models.First[models.ApplicationSetting](u.Ctx, "id", "application_id=$1", r.ID())
	if err == nil && settings == nil {
		err = errors.New("the application has no settings")
	}
	return settings, err
}

// Server is destination.server, or nil.
func (r *Resource) Server(u *apiwrite.Unit) (*models.Server, error) {
	table := "standalone_dockers"
	if strings.HasSuffix(r.Text("destination_type"), "SwarmDocker") {
		table = "swarm_dockers"
	}
	return models.First[models.Server](u.Ctx, "id", "id=(SELECT server_id FROM "+table+" WHERE id=$1)", r.Raw("destination_id"))
}

// Timezone is getServerTimezone(). The empty name stands for UTC.
func Timezone(u *apiwrite.Unit, server *models.Server) (string, error) {
	if server == nil {
		return "", nil
	}
	settings, err := models.SettingsOf(u.Ctx, server.ID)
	if err != nil || settings == nil {
		return "", err
	}
	return settings.ServerTimezone, nil
}

// Validate is $request->validate() with the default messages.
func Validate(c *webauth.Context, fields ...apiwrite.FieldRules) (apiwrite.Input, error) {
	in := c.Form()
	if errs := in.Validate(nil, fields...); errs.Any() {
		return in, webauth.Errors(errs)
	}
	return in, nil
}

type handler func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error)

// InUnit runs a handler in one transaction for the user.
func InUnit(h handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var response *webauth.Response
		err := c.Write(func(u *apiwrite.Unit) (err error) {
			response, err = h(c, u)
			return err
		})
		return response, err
	}
}

// InTransaction is DB::transaction(): a failure undoes only its own writes, and its audit events keep the order of PHP.
func InTransaction(p *resources.Page, fn func() error) error {
	return p.Unit.Savepoint(func() error { return p.Unit.InTransaction(fn) })
}

// SaveSettings is saveApplicationSettingsWithAudit().
func SaveSettings(u *apiwrite.Unit, app *Resource, settings *models.ApplicationSetting, attributes *apiwrite.Map) error {
	rec, err := models.Record(u.Ctx, settings)
	if err != nil {
		return err
	}
	if err := rec.Fill(attributes); err != nil {
		return err
	}
	changed := []any{}
	for _, field := range rec.Dirty() {
		if !apiwrite.LooseEqual(rec.Original(field), rec.Get(field)) {
			changed = append(changed, field)
		}
	}
	if err := u.Save(rec); err != nil || len(changed) == 0 {
		return err
	}
	return u.Audit("ui.application.settings_updated", apiwrite.M("team_id", app.Team, "application_uuid", app.UUID(), "application_name", app.Get("name"), "changed_fields", changed))
}

func DeploymentURL(c *webauth.Context, app *Resource, uuid string) string {
	return c.Path("project.application.deployment.show", app.Parameters("deployment_uuid", uuid)...)
}
