// Package scansettings has the scan rules of each level: the instance, a team, a server, an application, a database or a service.
package scansettings

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/vulnerabilities"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/models"
)

const morph = `App\Models\`

// Scope is a level of the scan rules (ScanSettingsScope): the instance, a team, a server, an application, a database or a
// service. The user may see it.
type Scope struct {
	Kind string
	UUID any // The scope_uuid of the request: a string or nil.

	c    *webauth.Context
	Unit *apiwrite.Unit
	// Team owns the scope. It is nil for the instance.
	Team *int64
	// Record is the team, the server or the resource. It is nil for the instance.
	Record *apiwrite.Record
	place  *webplace.Place
	access *webauth.Access
	// Settings are the settings of an application.
	Settings *models.ApplicationSetting
}

// Load is ScanSettingsScope::load().
func Load(c *webauth.Context, u *apiwrite.Unit, kind string, uuid any) (*Scope, error) {
	s := &Scope{Kind: kind, UUID: uuid, c: c, Unit: u}
	id := apiwrite.String(uuid)
	var err error
	switch kind {
	case "instance":
		if !c.User.InstanceAdmin() {
			return nil, &webauth.Abort{Status: http.StatusForbidden}
		}
		return s, nil
	case "team":
		if id == "" || strings.Trim(id, "0123456789") != "" {
			return nil, webauth.NotFound
		}
		s.Record, err = webplace.First(u, "team", "id", "id::text=ltrim($1,'0') OR (id=0 AND ltrim($1,'0')='')", id)
	case "server":
		s.Record, err = webplace.First(u, "server", "id", "uuid=$1", id)
	case "application", "service":
		s.Record, err = webplace.First(u, kind, "id", "uuid=$1", id)
	case "database":
		for _, model := range apiwrite.Databases {
			if s.Record, err = webplace.First(u, model, "id", "uuid=$1", id); err != nil || s.Record != nil {
				break
			}
		}
	default:
		return nil, webauth.NotFound
	}
	if err != nil {
		return nil, err
	}
	if s.Record == nil {
		return nil, webauth.NotFound
	}
	var team int64
	switch kind {
	case "team":
		team = s.Record.ID()
	case "server":
		team = apiwrite.Int(s.Record.Raw("team_id"))
	default:
		err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", s.Record.Raw("environment_id")).Scan(&team)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, webauth.NotFound
		} else if err != nil {
			return nil, err
		}
	}
	if c.User.TeamByID(team) == nil {
		return nil, webauth.NotFound
	}
	s.Team = &team
	if s.access, err = c.AccessTo(team); err != nil {
		return nil, err
	}
	if !s.isResource() && !s.access.WholeTeam() {
		return nil, webauth.NotFound
	}
	if s.isResource() {
		// The place is missing when the grants of the user do not cover the resource. VisibleThroughAccessGrants hides it.
		if s.place, err = webplace.Of(c, u, kind, s.Record); err != nil {
			return nil, err
		}
		if s.place == nil {
			return nil, webauth.NotFound
		}
	}
	if kind == "application" {
		s.Settings, err = models.First[models.ApplicationSetting](u.Ctx, "id", "application_id=$1", s.Record.ID())
		if err == nil && s.Settings == nil {
			err = errors.New("the application has no settings")
		}
	}
	return s, err
}

// ignoreOnly tells whether the scope only lists its ignores.
func (s *Scope) ignoreOnly() bool { return s.Kind == "database" || s.Kind == "service" }

// isResource tells whether the scope is a resource with its own Security page.
func (s *Scope) isResource() bool { return s.Kind == "application" || s.ignoreOnly() }

func (s *Scope) canEdit() (bool, error) {
	err := s.Authorize()
	var abort *webauth.Abort
	if errors.As(err, &abort) {
		return false, nil
	}
	return err == nil, err
}

// Authorize is authorizeEdit().
func (s *Scope) Authorize() error {
	allowed, denied := true, &webauth.Abort{Status: http.StatusForbidden}
	switch s.Kind {
	case "instance":
		allowed = s.c.User.InstanceAdmin()
	case "team":
		// The rules of a team apply to each of its resources, so they need write access to the whole team.
		allowed = s.access.Allows("write", "", "", "")
	case "server":
		allowed, denied = s.c.User.TeamByID(*s.Team).Admin(), webauth.Forbidden
	default:
		return s.place.Authorize("update")
	}
	if allowed {
		return nil
	}
	return denied
}

// class is the scope_type of the rules of the scope, or nil for the instance.
func (s *Scope) class() any {
	if s.Record == nil {
		return nil
	}
	return s.Record.Model.Class
}

// policy is ImageScanPolicyResolver::forScope(): the stored rules of the scope, or nil.
func (s *Scope) policy() (*models.ImageScanPolicy, error) {
	if s.Record == nil {
		return models.First[models.ImageScanPolicy](s.Unit.Ctx, "id", "scope_type IS NULL")
	}
	return models.First[models.ImageScanPolicy](s.Unit.Ctx, "id", "scope_type=$1 AND scope_id=$2", s.class(), s.Record.ID())
}

// savePolicy stores one rule of the scope.
func (s *Scope) savePolicy(column string, value any) error {
	policy, err := s.policy()
	if err != nil {
		return err
	}
	if policy != nil {
		return models.Update(s.Unit.Ctx, policy, apiwrite.M(column, value))
	}
	attributes := apiwrite.M()
	if s.Record != nil {
		attributes = apiwrite.M("scope_type", s.class(), "scope_id", s.Record.ID())
	}
	attributes.Set(column, value)
	_, err = models.Create[models.ImageScanPolicy](s.Unit.Ctx, attributes)
	return err
}

// rulesOf are the options of the select fields. Without a policy, each one is empty.
func rulesOf(policy *models.ImageScanPolicy) map[string]string {
	if policy == nil {
		return nil
	}
	return map[string]string{"gate_mode": phpvalue.OrEmpty(policy.GateMode), "on_scan_error": phpvalue.OrEmpty(policy.OnScanError), "count_medium": option(policy.CountMedium)}
}

// inherited are the rules that the scope gets from the levels above it, each with the name of the level.
func (s *Scope) inherited() (values, sources map[string]string, err error) {
	values = map[string]string{"gate_mode": "off", "on_scan_error": "deploy", "count_medium": "0"}
	sources = map[string]string{"gate_mode": "Coolify", "on_scan_error": "Coolify", "count_medium": "Coolify"}
	level := func(name, class string, id any) error {
		where, args := "scope_type=$1 AND scope_id=$2", []any{class, id}
		if class == "" {
			where, args = "scope_type IS NULL", nil
		}
		policy, err := models.First[models.ImageScanPolicy](s.Unit.Ctx, "id", where, args...)
		if err != nil {
			return err
		}
		for field, value := range rulesOf(policy) {
			if value != "" {
				values[field], sources[field] = value, name
			}
		}
		return nil
	}
	if err := level("Coolify", "", nil); err != nil {
		return nil, nil, err
	}
	if s.Kind != "team" {
		if err := level("team", morph+"Team", *s.Team); err != nil {
			return nil, nil, err
		}
	}
	if s.Kind == "application" {
		table := map[string]string{morph + "StandaloneDocker": "standalone_dockers", morph + "SwarmDocker": "swarm_dockers"}[s.Record.Text("destination_type")]
		if table != "" {
			var server int64
			err := s.Unit.Tx.QueryRowContext(s.Unit.Ctx, "SELECT s.id FROM "+table+" d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.id=$1",
				s.Record.Raw("destination_id")).Scan(&server)
			if err == nil {
				err = level("server", morph+"Server", server)
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, nil, err
			}
		}
	}
	return values, sources, nil
}

// option is the value of a select field: "" inherits.
func option(value *bool) string {
	switch {
	case value == nil:
		return ""
	case *value:
		return "1"
	}
	return "0"
}

var (
	gateModes = []inertia.Props{
		inertia.P("value", "off", "label", "Off"),
		inertia.P("value", "on", "label", "On", "description", "Blocks a deploy when the new image adds a problem that attackers are using or are likely to use."),
		inertia.P("value", "strict", "label", "Strict",
			"description", "Also blocks critical, high, and counted medium problems that have a fix, and operating systems that no longer get security fixes."),
	}
	onErrors    = []inertia.Props{inertia.P("value", "deploy", "label", "Deploy anyway"), inertia.P("value", "block", "label", "Block the deploy")}
	countMedium = []inertia.Props{inertia.P("value", "1", "label", "Yes"), inertia.P("value", "0", "label", "No")}
)

func labelOf(options []inertia.Props, value string) string {
	for _, o := range options {
		if o.Get("value") == value {
			label, _ := o.Get("label").(string)
			return label
		}
	}
	return ""
}

func (s *Scope) inheritLabels() (any, error) {
	if s.Record == nil || s.ignoreOnly() {
		return nil, nil
	}
	values, sources, err := s.inherited()
	if err != nil {
		return nil, err
	}
	label := func(field string, options []inertia.Props) string {
		return "Use " + sources[field] + " default (" + labelOf(options, values[field]) + ")"
	}
	return inertia.P("gate_mode", label("gate_mode", gateModes), "on_scan_error", label("on_scan_error", onErrors), "count_medium", label("count_medium", countMedium)), nil
}

func (s *Scope) values() (inertia.Props, error) {
	gate, onError, medium, appScan, builds, newServers := "", "", "", "1", "", "0"
	if !s.ignoreOnly() {
		policy, err := s.policy()
		if err != nil {
			return nil, err
		}
		rules := rulesOf(policy)
		gate, onError, medium = rules["gate_mode"], rules["on_scan_error"], rules["count_medium"]
		if s.Settings != nil {
			appScan, builds = option(&s.Settings.IsImageScanEnabled), option(s.Settings.ImageBuildsByTeam)
		}
		if s.Kind == "team" {
			newServers = option(new(s.Record.Raw("scan_images_on_new_servers") == true))
		}
	}
	return inertia.P("gateMode", gate, "onScanError", onError, "countMedium", medium, "appScanEnabled", appScan, "buildsByTeam", builds, "scanNewServers", newServers), nil
}

// parts are the applications and databases of a service.
func (s *Scope) parts() ([]*apiwrite.Record, error) {
	if s.Kind != "service" {
		return nil, nil
	}
	apps, err := s.Unit.List("service_application", "id", "service_id=$1", s.Record.ID())
	if err != nil {
		return nil, err
	}
	databases, err := s.Unit.List("service_database", "id", "service_id=$1", s.Record.ID())
	return append(apps, databases...), err
}

// ownKeys are the owners whose ignores belong to the page of a resource: the resource and the parts of a service.
func (s *Scope) ownKeys(parts []*apiwrite.Record) []string {
	keys := []string{}
	for _, owner := range append(parts, s.Record) {
		keys = append(keys, ownerKey(owner.Model.Class, owner.ID()))
	}
	return keys
}

func ownerKey(class string, id any) string { return class + ":" + apiwrite.String(id) }

const ignoredFor = "resource_type||':'||resource_id=ANY($2)"

// ignores are the rows of the ignores table.
func (s *Scope) ignores() ([]inertia.Props, error) {
	rows := []inertia.Props{}
	if s.Kind != "team" && !s.isResource() {
		return rows, nil
	}
	parts, err := s.parts()
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, part := range parts {
		name := part.Text("human_name")
		if name == "" || name == "0" {
			name = part.Text("name")
		}
		names[ownerKey(part.Model.Class, part.ID())] = name
	}
	where, order, args := "team_id=$1 AND resource_id IS NULL", "created_at DESC", []any{*s.Team}
	if s.Kind != "team" {
		where, order, args = "team_id=$1 AND (resource_id IS NULL OR "+ignoredFor+")", "resource_id IS NULL, created_at DESC", append(args, s.ownKeys(parts))
	}
	list, err := models.List[models.ImageScanIgnore](s.Unit.Ctx, order, where, args...)
	if err != nil {
		return nil, err
	}
	for _, ignore := range list {
		teamWide, expires, setFor := ignore.ResourceID == nil, "Never", "All team resources"
		if ignore.ExpiresAt != nil {
			expires = ignore.ExpiresAt.Format(time.DateOnly)
		}
		if !teamWide {
			class := ""
			if ignore.ResourceType != nil {
				class = *ignore.ResourceType
			}
			var known bool
			if setFor, known = names[ownerKey(class, *ignore.ResourceID)]; !known {
				setFor = "This resource"
			}
		}
		rows = append(rows, inertia.P("uuid", ignore.UUID, "vulnerabilityId", ignore.VulnerabilityID, "package", ignore.Package,
			"reason", ignore.Reason, "expires", expires, "setFor", setFor, "isTeamWide", teamWide))
	}
	return rows, nil
}

// State is the data of components/image-scan/ScanSettings.svelte.
func (s *Scope) State() (inertia.Props, error) {
	values, err := s.values()
	if err != nil {
		return nil, err
	}
	canEdit, err := s.canEdit()
	if err != nil {
		return nil, err
	}
	labels, err := s.inheritLabels()
	if err != nil {
		return nil, err
	}
	ignores, err := s.ignores()
	if err != nil {
		return nil, err
	}
	return inertia.P("values", values, "canEdit", canEdit, "inheritLabels", labels, "gateModeOptions", gateModes, "onScanErrorOptions", onErrors,
		"countMediumOptions", countMedium, "appScanOn", s.Settings == nil || s.Settings.IsImageScanEnabled,
		"isDockerImage", s.Kind == "application" && s.Record.Text("build_pack") == "dockerimage", "showsIgnores", s.Kind == "team" || s.isResource(),
		// The team settings page opens the session team.
		"showsTeamSettingsLink", s.isResource() && s.c.Team != nil && s.c.Team.ID == *s.Team && s.access.WholeTeam(),
		"teamSettingsUrl", s.c.Path("team.image-scanning"), "ignores", ignores), nil
}

// OwnIgnore finds an ignore that the page of the scope can remove.
func (s *Scope) OwnIgnore(uuid string) (*models.ImageScanIgnore, error) {
	ignore := func(where string, args ...any) (*models.ImageScanIgnore, error) {
		return models.First[models.ImageScanIgnore](s.Unit.Ctx, "id", where, args...)
	}
	switch {
	case s.Kind == "team":
		return ignore("team_id=$1 AND resource_id IS NULL AND uuid=$2", *s.Team, uuid)
	case s.isResource():
		parts, err := s.parts()
		if err != nil {
			return nil, err
		}
		return ignore("team_id=$1 AND "+ignoredFor+" AND uuid=$3", *s.Team, s.ownKeys(parts), uuid)
	}
	return nil, nil
}

// TeamID is the team of the scope for the audit log, or nil for the instance.
func (s *Scope) TeamID() any {
	if s.Team == nil {
		return nil
	}
	return *s.Team
}

// Save stores a valid value. An empty value inherits.
func (s *Scope) Save(f field, text string) error {
	var value any
	if text != "" {
		value = text
	}
	if f.Column != "gate_mode" && f.Column != "on_scan_error" && value != nil {
		value = text == "1"
	}
	var err error
	switch f.Kind {
	case "":
		err = s.savePolicy(f.Column, value)
	case "application":
		err = models.Update(s.Unit.Ctx, s.Settings, apiwrite.M(f.Column, value))
	default:
		if err = s.Record.Set(f.Column, value); err == nil {
			err = s.Unit.Save(s.Record)
		}
	}
	if err != nil || f.Column != "count_medium" {
		return err
	}
	// The stored statuses count medium problems by this rule.
	switch s.Kind {
	case "application":
		return s.Refresh()
	case "instance":
		return s.refreshAllTeams()
	}
	RefreshTeam(s.Unit, *s.Team)
	return nil
}

func (s *Scope) Refresh() error {
	return vulnerabilities.RefreshResource(s.Unit, *s.Team, s.Kind, s.Record.UUID())
}

// refreshAllTeams refreshes every team with a scan.
func (s *Scope) refreshAllTeams() error {
	rows, err := s.Unit.Tx.QueryContext(s.Unit.Ctx, `SELECT DISTINCT team_id FROM servers WHERE deleted_at IS NULL AND id IN (SELECT server_id FROM image_scans) ORDER BY team_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var team int64
		if err := rows.Scan(&team); err != nil {
			return err
		}
		RefreshTeam(s.Unit, team)
	}
	return rows.Err()
}
