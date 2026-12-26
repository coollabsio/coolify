// Package webimagescan serves the scan settings of each level and the vulnerabilities page of a server.
package webimagescan

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
)

const morph = `App\Models\`

// scope is a level of the scan rules (ScanSettingsScope): the instance, a team, a server, an application, a database or a
// service. The user may see it.
type scope struct {
	kind string
	uuid any // The scope_uuid of the request: a string or nil.

	c *webauth.Context
	u *apiwrite.Unit
	// team owns the scope. It is nil for the instance.
	team *int64
	// record is the team, the server or the resource. It is nil for the instance.
	record *apiwrite.Record
	place  *webplace.Place
	access *webauth.Access
	// settings are the settings of an application.
	settings *apiwrite.Record
}

// load is ScanSettingsScope::load().
func load(c *webauth.Context, u *apiwrite.Unit, kind string, uuid any) (*scope, error) {
	s := &scope{kind: kind, uuid: uuid, c: c, u: u}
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
		s.record, err = webplace.First(u, "team", "id", "id::text=ltrim($1,'0') OR (id=0 AND ltrim($1,'0')='')", id)
	case "server":
		s.record, err = webplace.First(u, "server", "id", "uuid=$1", id)
	case "application", "service":
		s.record, err = webplace.First(u, kind, "id", "uuid=$1", id)
	case "database":
		for _, model := range apiwrite.Databases {
			if s.record, err = webplace.First(u, model, "id", "uuid=$1", id); err != nil || s.record != nil {
				break
			}
		}
	default:
		return nil, webauth.NotFound
	}
	if err != nil {
		return nil, err
	}
	if s.record == nil {
		return nil, webauth.NotFound
	}
	var team int64
	switch kind {
	case "team":
		team = s.record.ID()
	case "server":
		team = apiwrite.Int(s.record.Raw("team_id"))
	default:
		err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", s.record.Raw("environment_id")).Scan(&team)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, webauth.NotFound
		} else if err != nil {
			return nil, err
		}
	}
	if c.User.TeamByID(team) == nil {
		return nil, webauth.NotFound
	}
	s.team = &team
	if s.access, err = c.AccessTo(team); err != nil {
		return nil, err
	}
	if !s.isResource() && !s.access.WholeTeam() {
		return nil, webauth.NotFound
	}
	if s.isResource() {
		// The place is missing when the grants of the user do not cover the resource. VisibleThroughAccessGrants hides it.
		if s.place, err = webplace.Of(c, u, kind, s.record); err != nil {
			return nil, err
		}
		if s.place == nil {
			return nil, webauth.NotFound
		}
	}
	if kind == "application" {
		s.settings, err = webplace.First(u, "application_setting", "id", "application_id=$1", s.record.ID())
		if err == nil && s.settings == nil {
			err = errors.New("the application has no settings")
		}
	}
	return s, err
}

// ignoreOnly tells whether the scope only lists its ignores.
func (s *scope) ignoreOnly() bool { return s.kind == "database" || s.kind == "service" }

// isResource tells whether the scope is a resource with its own Security page.
func (s *scope) isResource() bool { return s.kind == "application" || s.ignoreOnly() }

func (s *scope) canEdit() (bool, error) {
	err := s.authorize()
	var abort *webauth.Abort
	if errors.As(err, &abort) {
		return false, nil
	}
	return err == nil, err
}

// authorize is authorizeEdit().
func (s *scope) authorize() error {
	allowed, denied := true, &webauth.Abort{Status: http.StatusForbidden}
	switch s.kind {
	case "instance":
		allowed = s.c.User.InstanceAdmin()
	case "team":
		// The rules of a team apply to each of its resources, so they need write access to the whole team.
		allowed = s.access.Allows("write", "", "", "")
	case "server":
		allowed, denied = s.c.User.TeamByID(*s.team).Admin(), webauth.Forbidden
	default:
		return s.place.Authorize("update")
	}
	if allowed {
		return nil
	}
	return denied
}

// class is the scope_type of the rules of the scope, or nil for the instance.
func (s *scope) class() any {
	if s.record == nil {
		return nil
	}
	return s.record.Model.Class
}

// policy is ImageScanPolicyResolver::forScope(): the stored rules of the scope or a new record.
func (s *scope) policy() (*apiwrite.Record, error) {
	stored, err := rules(s.u, s.class(), s.record)
	if err != nil || stored != nil {
		return stored, err
	}
	created := s.u.New("image_scan_policy")
	if s.record != nil {
		if err := created.Fill(apiwrite.M("scope_type", s.class(), "scope_id", s.record.ID())); err != nil {
			return nil, err
		}
	}
	return created, nil
}

func rules(u *apiwrite.Unit, class any, owner *apiwrite.Record) (*apiwrite.Record, error) {
	if owner == nil {
		return webplace.First(u, "image_scan_policy", "id", "scope_type IS NULL")
	}
	return webplace.First(u, "image_scan_policy", "id", "scope_type=$1 AND scope_id=$2", class, owner.ID())
}

// inherited are the rules that the scope gets from the levels above it, each with the name of the level.
func (s *scope) inherited() (values, sources map[string]string, err error) {
	values = map[string]string{"gate_mode": "off", "on_scan_error": "deploy", "count_medium": "0"}
	sources = map[string]string{"gate_mode": "Coolify", "on_scan_error": "Coolify", "count_medium": "Coolify"}
	level := func(name, class string, id any) error {
		where, args := "scope_type=$1 AND scope_id=$2", []any{class, id}
		if class == "" {
			where, args = "scope_type IS NULL", nil
		}
		row, err := webplace.First(s.u, "image_scan_policy", "id", where, args...)
		if err != nil || row == nil {
			return err
		}
		for field := range values {
			if value := option(row.Raw(field)); value != "" {
				values[field], sources[field] = value, name
			}
		}
		return nil
	}
	if err := level("Coolify", "", nil); err != nil {
		return nil, nil, err
	}
	if s.kind != "team" {
		if err := level("team", morph+"Team", *s.team); err != nil {
			return nil, nil, err
		}
	}
	if s.kind == "application" {
		table := map[string]string{morph + "StandaloneDocker": "standalone_dockers", morph + "SwarmDocker": "swarm_dockers"}[s.record.Text("destination_type")]
		if table != "" {
			var server int64
			err := s.u.Tx.QueryRowContext(s.u.Ctx, "SELECT s.id FROM "+table+" d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.id=$1",
				s.record.Raw("destination_id")).Scan(&server)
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
func option(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case bool:
		if v {
			return "1"
		}
		return "0"
	}
	return apiwrite.String(value)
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

func (s *scope) inheritLabels() (any, error) {
	if s.record == nil || s.ignoreOnly() {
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

func (s *scope) values() (inertia.Props, error) {
	gate, onError, medium, appScan, builds, newServers := "", "", "", "1", "", "0"
	if !s.ignoreOnly() {
		policy, err := s.policy()
		if err != nil {
			return nil, err
		}
		gate, onError, medium = option(policy.Raw("gate_mode")), option(policy.Raw("on_scan_error")), option(policy.Raw("count_medium"))
		if s.settings != nil {
			appScan, builds = option(s.settings.Raw("is_image_scan_enabled") == true), option(s.settings.Raw("image_builds_by_team"))
		}
		if s.kind == "team" {
			newServers = option(s.record.Raw("scan_images_on_new_servers") == true)
		}
	}
	return inertia.P("gateMode", gate, "onScanError", onError, "countMedium", medium, "appScanEnabled", appScan, "buildsByTeam", builds, "scanNewServers", newServers), nil
}

// parts are the applications and databases of a service.
func (s *scope) parts() ([]*apiwrite.Record, error) {
	if s.kind != "service" {
		return nil, nil
	}
	apps, err := s.u.List("service_application", "id", "service_id=$1", s.record.ID())
	if err != nil {
		return nil, err
	}
	databases, err := s.u.List("service_database", "id", "service_id=$1", s.record.ID())
	return append(apps, databases...), err
}

// ownKeys are the owners whose ignores belong to the page of a resource: the resource and the parts of a service.
func (s *scope) ownKeys(parts []*apiwrite.Record) []string {
	keys := []string{}
	for _, owner := range append(parts, s.record) {
		keys = append(keys, ownerKey(owner.Model.Class, owner.ID()))
	}
	return keys
}

func ownerKey(class string, id any) string { return class + ":" + apiwrite.String(id) }

const ignoredFor = "resource_type||':'||resource_id=ANY($2)"

// ignores are the rows of the ignores table.
func (s *scope) ignores() ([]inertia.Props, error) {
	rows := []inertia.Props{}
	if s.kind != "team" && !s.isResource() {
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
	where, order, args := "team_id=$1 AND resource_id IS NULL", "created_at DESC", []any{*s.team}
	if s.kind != "team" {
		where, order, args = "team_id=$1 AND (resource_id IS NULL OR "+ignoredFor+")", "resource_id IS NULL, created_at DESC", append(args, s.ownKeys(parts))
	}
	list, err := s.u.List("image_scan_ignore", order, where, args...)
	if err != nil {
		return nil, err
	}
	for _, ignore := range list {
		teamWide, expires, setFor := ignore.Raw("resource_id") == nil, "Never", "All team resources"
		if ignore.Raw("expires_at") != nil {
			expires = apiwrite.String(ignore.Raw("expires_at"))[:len(time.DateOnly)]
		}
		if !teamWide {
			var known bool
			if setFor, known = names[ownerKey(ignore.Text("resource_type"), ignore.Raw("resource_id"))]; !known {
				setFor = "This resource"
			}
		}
		rows = append(rows, inertia.P("uuid", ignore.UUID(), "vulnerabilityId", ignore.Get("vulnerability_id"), "package", ignore.Get("package"),
			"reason", ignore.Text("reason"), "expires", expires, "setFor", setFor, "isTeamWide", teamWide))
	}
	return rows, nil
}

// state is the data of components/image-scan/ScanSettings.svelte.
func (s *scope) state() (inertia.Props, error) {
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
		"countMediumOptions", countMedium, "appScanOn", s.settings == nil || s.settings.Raw("is_image_scan_enabled") == true,
		"isDockerImage", s.kind == "application" && s.record.Text("build_pack") == "dockerimage", "showsIgnores", s.kind == "team" || s.isResource(),
		// The team settings page opens the session team.
		"showsTeamSettingsLink", s.isResource() && s.c.Team != nil && s.c.Team.ID == *s.team && s.access.WholeTeam(),
		"teamSettingsUrl", s.c.Path("team.image-scanning"), "ignores", ignores), nil
}

// ownIgnore finds an ignore that the page of the scope can remove.
func (s *scope) ownIgnore(uuid string) (*apiwrite.Record, error) {
	switch {
	case s.kind == "team":
		return webplace.First(s.u, "image_scan_ignore", "id", "team_id=$1 AND resource_id IS NULL AND uuid=$2", *s.team, uuid)
	case s.isResource():
		parts, err := s.parts()
		if err != nil {
			return nil, err
		}
		return webplace.First(s.u, "image_scan_ignore", "id", "team_id=$1 AND "+ignoredFor+" AND uuid=$3", *s.team, s.ownKeys(parts), uuid)
	}
	return nil, nil
}

// teamID is the team of the scope for the audit log, or nil for the instance.
func (s *scope) teamID() any {
	if s.team == nil {
		return nil
	}
	return *s.team
}
