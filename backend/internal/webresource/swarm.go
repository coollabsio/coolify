package webresource

import (
	"encoding/base64"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
	"github.com/jackc/pgx/v5/pgconn"
)

func init() {
	AddSection(Section{Routes: []string{"project.application.swarm"}, Component: "Swarm", Props: swarmProps})
	AddAction([]string{"application"}, "swarm.save", Action("", saveSwarm))
}

const swarmDeprecated = "Docker Swarm is deprecated and will be removed in Coolify v5. Coolify v5 will be replacing Swarm with native Docker Compose replicas and our own scaling solution. Existing Swarm deployments will continue to work on v4 as-is. We do not recommend setting up new Swarm deployments for the time being."

func swarmProps(p *Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	workers, err := p.setting("is_swarm_only_worker_nodes")
	if err != nil {
		return nil, err
	}
	constraints := any(nil)
	if stored := p.Record.Text("swarm_placement_constraints"); filled(stored) {
		constraints = decodeBase64(stored)
	}
	return inertia.P("canUpdate", update, "deprecation", swarmDeprecated,
		"form", inertia.P("swarmReplicas", apiwrite.Int(p.Record.Raw("swarm_replicas")), "swarmPlacementConstraints", constraints, "isSwarmOnlyWorkerNodes", apiwrite.Bool(workers)),
		"url", p.Link("swarm.save")), nil
}

func saveSwarm(p *Page) (*webauth.Response, error) {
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
		return Error(p.Context, E(errs.Summary()))
	}
	constraints := any(nil)
	if text := in.Text("swarmPlacementConstraints"); filled(text) {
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
	err := p.Unit.Savepoint(func() error { return p.Unit.Save(rec) })
	if apiwrite.IsUniqueViolation(err) {
		return refusal("Duplicate entry found. Please use a different name.")
	}
	var refused *pgconn.PgError
	if errors.As(err, &refused) && (strings.HasPrefix(refused.Code, "22") || strings.HasPrefix(refused.Code, "23")) {
		return refusal("The database refuses a value: " + refused.Message + ".")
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
	settings, err := webplace.First(p.Unit, "application_setting", "id", "application_id=$1", p.Record.ID())
	if err != nil {
		return nil, err
	}
	p.settings = settings
	return settings, p.set(settings, pairs...)
}

func (p *Page) saveSettings(settings *apiwrite.Record, changed []string) error {
	if err := p.save(settings); err != nil || len(changed) == 0 {
		return err
	}
	return p.Unit.Audit("ui.application.settings_updated", apiwrite.M("team_id", p.TeamID, "application_uuid", p.Record.UUID(), "application_name", p.Record.Get("name"), "changed_fields", changed))
}
