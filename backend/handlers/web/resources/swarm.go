package resources

import (
	"encoding/base64"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
	"github.com/jackc/pgx/v5/pgconn"
)

// Swarm is the section "Swarm".
var Swarm = Section{Component: "Swarm", Props: swarmProps}

const swarmDeprecated = "Docker Swarm is deprecated and will be removed in Coolify v5. Coolify v5 will be replacing Swarm with native Docker Compose replicas and our own scaling solution. Existing Swarm deployments will continue to work on v4 as-is. We do not recommend setting up new Swarm deployments for the time being."

func swarmProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	settings, err := p.Settings()
	if err != nil {
		return nil, err
	}
	constraints := any(nil)
	if stored := p.Record.Text("swarm_placement_constraints"); apiwrite.Bool(stored) {
		constraints = decodeBase64(stored)
	}
	return inertia.P("canUpdate", update, "deprecation", swarmDeprecated,
		"form", inertia.P("swarmReplicas", apiwrite.Int(p.Record.Raw("swarm_replicas")), "swarmPlacementConstraints", constraints, "isSwarmOnlyWorkerNodes", settings != nil && settings.IsSwarmOnlyWorkerNodes),
		"url", p.Link("swarm.save")), nil
}

func SaveSwarm(p *Page) (*webauth.Response, error) {
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	if host == nil || !host.Swarm {
		return nil, &webauth.Abort{Status: 404}
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("swarmReplicas", "required|integer"), apiwrite.F("swarmPlacementConstraints", "nullable|string"),
		apiwrite.F("isSwarmOnlyWorkerNodes", "required|boolean")); errs.Any() {
		return Error(p.Context, phpvalue.EscapeHTML(errs.Summary()))
	}
	constraints := any(nil)
	if text := in.Text("swarmPlacementConstraints"); apiwrite.Bool(text) {
		constraints = base64.StdEncoding.EncodeToString([]byte(text))
	}
	if err := p.set(p.Record, "swarm_replicas", apiwrite.Int(in.Get("swarmReplicas")), "swarm_placement_constraints", constraints); err != nil {
		return nil, err
	}
	if err := p.save(p.Record); err != nil {
		return nil, err
	}
	if err := p.SaveSettings("is_swarm_only_worker_nodes", in.Boolean("isSwarmOnlyWorkerNodes", false)); err != nil {
		return nil, err
	}
	return Success(p.Context, "Swarm settings updated.")
}

func (p *Page) set(rec *apiwrite.Record, pairs ...any) error {
	for i := 0; i < len(pairs); i += 2 {
		if err := rec.Set(pairs[i].(string), pairs[i+1]); err != nil {
			return err
		}
	}
	return nil
}

// save is $model->save(). PHP shows the SQL error of a value that the database refuses. Go shows its reason only.
func (p *Page) save(rec *apiwrite.Record) error {
	return p.saved(func() error { return p.Unit.Save(rec) })
}

func (p *Page) saved(write func() error) error {
	err := p.Unit.Savepoint(write)
	if apiwrite.IsUniqueViolation(err) {
		return webauth.Refusal("Duplicate entry found. Please use a different name.")
	}
	var refused *pgconn.PgError
	if errors.As(err, &refused) && (strings.HasPrefix(refused.Code, "22") || strings.HasPrefix(refused.Code, "23")) {
		return webauth.Refusal("The database refuses a value: " + refused.Message + ".")
	}
	return err
}

// SaveSettings sets fields of the application settings with saveApplicationSettingsWithAudit().
func (p *Page) SaveSettings(pairs ...any) error {
	settings, err := p.changeSettings(pairs...)
	if err != nil {
		return err
	}
	return p.saveSettings(settings, settings.ChangedFields())
}

// saveAdvancedSettings sets fields of the application settings with SaveApplicationAdvancedSettings::saveSetting(). Unlike
// SaveSettings it also records a change between null and an empty value.
func (p *Page) saveAdvancedSettings(pairs ...any) error {
	settings, err := p.changeSettings(pairs...)
	if err != nil {
		return err
	}
	return p.saveSettings(settings, settings.Dirty())
}

func (p *Page) changeSettings(pairs ...any) (*apiwrite.Record, error) {
	settings, err := p.freshSettings()
	if err != nil {
		return nil, err
	}
	rec, err := models.Record(p.Unit.Ctx, settings)
	if err != nil {
		return nil, err
	}
	return rec, p.set(rec, pairs...)
}

func (p *Page) saveSettings(settings *apiwrite.Record, changed []string) error {
	if err := p.save(settings); err != nil || len(changed) == 0 {
		return err
	}
	return p.Unit.Audit("ui.application.settings_updated", apiwrite.M("team_id", p.TeamID, "application_uuid", p.Record.UUID(), "application_name", p.Record.Get("name"), "changed_fields", changed))
}
