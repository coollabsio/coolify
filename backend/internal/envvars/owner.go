// Package envvars ports app/Models/EnvironmentVariable.php and SharedEnvironmentVariable.php: the
// model events, the references to shared variables and the values that a container gets.
//
// A package that writes a variable must import envvars, because its init() registers the model code
// in apiwrite.
package envvars

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/models"
)

const variables = "environment_variable"

// Owner is the application, service or standalone database that has the variables, with its parents.
type Owner struct {
	*apiwrite.Record
	Team, Project, Environment   int64
	ProjectUUID, EnvironmentUUID string
	// Server is $resource->server, or the server of the destination. It is nil without one.
	Server *int64

	unit     *apiwrite.Unit
	settings *models.ApplicationSetting
}

// PlaceOf is the owner for a resource that the environment does not have yet. It can only check references.
func PlaceOf(u *apiwrite.Unit, team int64, projectUUID, environmentUUID string) *Owner {
	return &Owner{Team: team, ProjectUUID: projectUUID, EnvironmentUUID: environmentUUID, unit: u}
}

// OwnerOf reads the parents of a resource that the caller already authorized.
func OwnerOf(u *apiwrite.Unit, resource *apiwrite.Record) (*Owner, error) {
	o := &Owner{Record: resource, unit: u}
	server := "NULL"
	if resource.Model.Type == "service" {
		server = "r.server_id"
	}
	from, where, args := `"`+resource.Model.Table+`" r`, "r.id=$1", []any{resource.ID()}
	if !resource.Exists {
		from, where = "(SELECT $1::bigint AS environment_id,$2::bigint AS destination_id,$3::text AS destination_type,$4::bigint AS server_id) r", "true"
		args = []any{resource.Raw("environment_id"), resource.Raw("destination_id"), resource.Raw("destination_type"), resource.Raw("server_id")}
	}
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT p.team_id,p.id,e.id,p.uuid,e.uuid,COALESCE(own.id,target.id)
 FROM `+from+` JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
 LEFT JOIN servers own ON own.id=`+server+` AND own.deleted_at IS NULL
 LEFT JOIN servers target ON target.id=COALESCE(d.server_id,w.server_id) AND target.deleted_at IS NULL
 WHERE `+where, args...).Scan(&o.Team, &o.Project, &o.Environment, &o.ProjectUUID, &o.EnvironmentUUID, &o.Server)
	return o, err
}

// Of is $variable->resourceable. It is nil when the resource is gone.
func Of(u *apiwrite.Unit, variable *apiwrite.Record) (*Owner, error) {
	if owner, ok := variable.Extra["owner"].(*Owner); ok && owner.unit == u {
		return owner, nil
	}
	class := variable.Text("resourceable_type")
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		if apiwrite.ModelOf(kind).Class != class {
			continue
		}
		list, err := u.List(kind, "id", "id=$1", variable.Raw("resourceable_id"))
		if err != nil || len(list) == 0 {
			return nil, err
		}
		owner, err := OwnerOf(u, list[0])
		if err == nil {
			owner.adopt(variable)
		}
		return owner, err
	}
	return nil, nil
}

func (o *Owner) adopt(variable *apiwrite.Record) {
	if variable.Extra == nil {
		variable.Extra = map[string]any{}
	}
	variable.Extra["owner"] = o
}

func (o *Owner) isApplication() bool { return o.Model.Type == "application" }
func (o *Owner) isService() bool     { return o.Model.Type == "service" }

// applicationSettings is $application->settings. It is nil without a row.
func (o *Owner) applicationSettings() (*models.ApplicationSetting, error) {
	if o.settings == nil {
		list, err := models.List[models.ApplicationSetting](o.unit.Ctx, "id", "application_id=$1", o.ID())
		if err != nil || len(list) == 0 {
			return nil, err
		}
		o.settings = list[0]
	}
	return o.settings, nil
}

// List reads the variables of the resource in the order of their IDs. preview is ignored for a
// service and a database, whose relation has no filter.
func (o *Owner) List(preview bool) ([]*models.EnvironmentVariable, error) {
	where, args := o.where(preview)
	return models.List[models.EnvironmentVariable](o.unit.Ctx, "id", where, args...)
}

// Find gives the variable with this key, or nil.
func (o *Owner) Find(key string, preview bool) (*models.EnvironmentVariable, error) {
	where, args := o.where(preview)
	return o.load(where+fmt.Sprintf(" AND key=$%d", len(args)+1), append(args, key)...)
}

// FindUUID gives the variable with this UUID, a production or a preview one, or nil.
func (o *Owner) FindUUID(uuid string) (*models.EnvironmentVariable, error) {
	return o.load("resourceable_type=$1 AND resourceable_id=$2 AND uuid=$3", o.Model.Class, o.ID(), uuid)
}

func (o *Owner) load(where string, args ...any) (*models.EnvironmentVariable, error) {
	return models.Load[models.EnvironmentVariable](o.unit.Ctx, where, args...)
}

// Edit is the record of a variable, to change it. The hooks of the record use this owner and do not read it again.
func (o *Owner) Edit(variable *models.EnvironmentVariable) (*apiwrite.Record, error) {
	rec, err := models.Record(o.unit.Ctx, variable)
	if err != nil {
		return nil, err
	}
	o.adopt(rec)
	return rec, nil
}

// Update is $variable->update($attributes).
func (o *Owner) Update(variable *models.EnvironmentVariable, attributes *apiwrite.Map) error {
	rec, err := o.Edit(variable)
	if err != nil {
		return err
	}
	if err := rec.Fill(attributes); err != nil {
		return err
	}
	return o.unit.Save(rec)
}

// Delete is $variable->delete().
func (o *Owner) Delete(variable *models.EnvironmentVariable) error {
	rec, err := o.Edit(variable)
	if err != nil {
		return err
	}
	return o.unit.Delete(rec)
}

func (o *Owner) where(preview bool) (string, []any) {
	where, args := "resourceable_type=$1 AND resourceable_id=$2", []any{o.Model.Class, o.ID()}
	if o.isApplication() {
		where, args = where+" AND is_preview=$3", append(args, preview)
	}
	return where, args
}

// New is $resource->environment_variables()->make($attributes).
func (o *Owner) New(attributes *apiwrite.Map) (*apiwrite.Record, error) {
	variable := o.unit.New(variables)
	o.adopt(variable)
	if err := variable.Fill(attributes); err != nil {
		return nil, err
	}
	return variable, variable.Fill(apiwrite.M("resourceable_id", o.ID(), "resourceable_type", o.Model.Class))
}

// Create is $resource->environment_variables()->create($attributes). ErrExists means that the
// resource already has the key.
func (o *Owner) Create(attributes *apiwrite.Map) (*apiwrite.Record, error) {
	variable, err := o.New(attributes)
	if err != nil {
		return nil, err
	}
	return variable, o.unit.Save(variable)
}

// FirstOrCreate is firstOrCreate(['key' => $key, 'is_preview' => $preview], $attributes).
func (o *Owner) FirstOrCreate(key string, preview bool, attributes *apiwrite.Map) (variable *apiwrite.Record, created bool, err error) {
	if variable, err = o.find(key, preview); err != nil || variable != nil {
		return variable, false, err
	}
	all := apiwrite.M("key", key)
	if preview {
		all.Set("is_preview", true)
	}
	for _, field := range attributes.Keys() {
		all.Set(field, attributes.Get(field))
	}
	if variable, err = o.Create(all); errors.Is(err, ErrExists) {
		variable, err = o.find(key, preview)
		return variable, false, err
	}
	return variable, err == nil, err
}

func (o *Owner) find(key string, preview bool) (*apiwrite.Record, error) {
	variable, err := o.Find(key, preview)
	if err != nil || variable == nil {
		return nil, err
	}
	return o.Edit(variable)
}

// UpdateOrCreate is updateOrCreate(['key' => $key, 'is_preview' => $preview], $attributes).
func (o *Owner) UpdateOrCreate(key string, preview bool, attributes *apiwrite.Map) (*apiwrite.Record, error) {
	variable, created, err := o.FirstOrCreate(key, preview, attributes)
	if err != nil || created {
		return variable, err
	}
	if err := variable.Fill(attributes); err != nil {
		return nil, err
	}
	return variable, o.unit.Save(variable)
}

// IsBuildpackControl is EnvironmentVariable::isBuildpackControlKey().
func IsBuildpackControl(key string) bool {
	return strings.HasPrefix(key, "NIXPACKS_") || strings.HasPrefix(key, "RAILPACK_")
}

// ReachesContainer is the scope withoutBuildOnlyBuildpackControlVariables: false for a buildpack
// variable that only the build reads.
func ReachesContainer(key string) bool {
	return !IsBuildpackControl(key) || slices.Contains([]string{
		"NIXPACKS_PHP_ROOT_DIR", "NIXPACKS_PHP_FALLBACK_PATH", "NIXPACKS_SPA_OUTPUT_DIR", "RAILPACK_SKIP_MIGRATIONS",
	}, key)
}

// Save is $variable->save().
func (o *Owner) Save(variable *apiwrite.Record) error { return o.unit.Save(variable) }
