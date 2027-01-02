package apiwrite

import (
	"slices"

	"app/internal/sqltext"
)

// Databases are the standalone database models in the order of
// STANDALONE_DATABASE_MODELS.
var Databases = []string{
	"standalone_postgresql", "standalone_redis", "standalone_mongodb", "standalone_mysql", "standalone_mariadb",
	"standalone_keydb", "standalone_dragonfly", "standalone_clickhouse", "standalone_influxdb", "standalone_sqlite",
}

// Resource is a record of the token team that the caller can see.
type Resource struct {
	*Record
	// UUIDs of the parents. Both are empty for a server.
	Project, Environment string
}

var labels = map[string]string{"application": "Application", "service": "Service", "database": "Database", "server": "Server", "project": "Project", "environment": "Environment"}

// Find loads an application, service, database, server, project or environment
// of the token team by its UUID. A record of another team and one outside the
// grants of the token or member give the same 404. The caller then uses
// Authorize, which gives the 403.
func (c *Call) Find(kind, uuid string) (*Resource, error) {
	kinds := []string{kind}
	if kind == "database" {
		kinds = Databases
	}
	for _, k := range kinds {
		rec, err := c.Load(k, "uuid=$1", uuid)
		if err != nil {
			return nil, err
		}
		if rec == nil {
			continue
		}
		// The API never returns the instance database.
		if k == "standalone_postgresql" && rec.ID() == 0 {
			break
		}
		res, err := c.locate(rec)
		if err != nil {
			return nil, err
		}
		if res != nil {
			return res, nil
		}
	}
	return nil, NotFound(labels[kind])
}

// FindRouted loads the resource of the uuid in the path. PHP reads $request->uuid in many actions, where a "uuid" field in
// the body or query wins. Go never does that: the grants of a token are checked against the path.
func (c *Call) FindRouted(kind string) (*Resource, error) { return c.Find(kind, c.Param("uuid")) }

func (c *Call) locate(rec *Record) (*Resource, error) {
	team, found, err := c.team(rec)
	if err != nil || !found || team != c.P.TeamID {
		return nil, err
	}
	res := &Resource{Record: rec}
	switch rec.Model.Type {
	case "server":
		return res, nil
	case "project":
		res.Project = rec.UUID()
	case "environment":
		res.Environment = rec.UUID()
		err = c.Tx.QueryRowContext(c.Ctx, "SELECT uuid FROM projects WHERE id=$1", rec.Raw("project_id")).Scan(&res.Project)
	default:
		err = c.Tx.QueryRowContext(c.Ctx, "SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", rec.Raw("environment_id")).Scan(&res.Project, &res.Environment)
	}
	if err != nil {
		return nil, err
	}
	if !c.visible(res) {
		return nil, nil
	}
	return res, nil
}

// Sees tells whether the caller can see a loaded record. Use it before an answer names a record that the caller did not open.
func (c *Call) Sees(rec *Record) (bool, error) {
	res, err := c.locate(rec)
	return res != nil, err
}

// visible is the VisibleThroughAccessGrants scope. A grant on a child also shows
// its project and environment.
func (c *Call) visible(res *Resource) bool {
	child := res.UUID()
	switch res.Model.Type {
	case "project", "environment":
		child = ""
	}
	for _, layer := range c.P.Layers {
		found := false
		for _, grant := range layer {
			if grant.Project != res.Project || res.Environment != "" && grant.Environment != "" && grant.Environment != res.Environment {
				continue
			}
			found = found || child == "" || grant.Resource == "" || grant.Resource == child
		}
		if !found {
			return false
		}
	}
	return true
}

func (c *Call) allows(level string, res *Resource) bool {
	child := res.UUID()
	switch res.Model.Type {
	case "project":
		return c.P.Allows(level, res.Project, "", "")
	case "environment":
		return c.P.Allows(level, res.Project, res.Environment, "")
	}
	return c.P.Allows(level, res.Project, res.Environment, child)
}

var abilityLevels = map[string]string{
	"view": "read", "viewSensitive": "read:sensitive", "delete": "delete", "deploy": "deploy", "stop": "deploy",
	"update": "write", "manage": "write", "manageEnvironment": "write", "manageBackups": "write", "uploadBackup": "write",
}

// Authorize is $this->authorize($ability, $resource) with the policy of the
// resource. Its error is the 403 with the message of that policy.
func (c *Call) Authorize(ability string, res *Resource) error {
	kind := res.Model.Type
	if kind == "server" {
		return c.authorizeServer(ability, res)
	}
	level := abilityLevels[ability]
	if level == "" {
		panic("unknown ability " + ability)
	}
	parent := kind == "project" || kind == "environment"
	if ability == "update" && !parent {
		reason, err := c.managedReason(res)
		if err != nil {
			return err
		}
		if reason != "" {
			return Denied(reason)
		}
	}
	if c.allows(level, res) || parent && ability == "view" {
		return nil
	}
	label := "database"
	if kind == "application" {
		label = kind
	}
	if kind != "service" && !parent {
		switch ability {
		case "update":
			return Denied("You need at least admin or owner permissions to update this " + label + ".")
		case "uploadBackup":
			return Denied("You need at least admin or owner permissions to upload backups for this " + label + ".")
		}
	}
	return Denied("")
}

// managedReason is ManagedResources::denyReason() for a resource that a
// coolify.json file manages.
func (c *Call) managedReason(res *Resource) (string, error) {
	if res.Raw("config_key") == nil {
		return "", nil
	}
	links, err := c.List("environment_config_link", "id", "environment_id=$1", res.Raw("environment_id"))
	if err != nil || len(links) == 0 || links[0].Raw("suspended_at") != nil {
		return "", err
	}
	canRead := c.P.Allows("read", res.Project, res.Environment, "")
	link := links[0]
	return ManagedReason(canRead, link.Text("mode"), link.Text("file_path"), link.Text("branch")), nil
}

// ManagedReason names the configuration source only for readers of the whole environment.
func ManagedReason(canRead bool, mode, path, branch string) string {
	details := ""
	if canRead {
		details = " (the API)"
		if mode == "git" {
			details = " (" + path + " on " + branch + ")"
		}
	}
	return "Managed by coolify.json" + details + ". Change the file, or ask a team admin to suspend the link."
}

func (c *Call) authorizeServer(ability string, res *Resource) error {
	switch ability {
	case "view":
		return nil
	case "viewSharedVariables", "viewTrafficAnalytics":
		return c.AuthorizeTeam("read", "")
	case "update", "delete", "manageProxy", "manageSentinel", "viewSentinel", "manageCaCertificate", "viewSecurity":
		if c.P.Admin {
			return nil
		}
		return Denied("")
	case "placeResource":
		return c.placeResource(res)
	}
	panic("unknown server ability " + ability)
}

func (c *Call) placeResource(res *Resource) error {
	wide := c.P.Allows("write", "", "", "")
	if res.ID() == 0 {
		if wide && c.P.Admin {
			return nil
		}
		return Denied("Only an admin can place resources on the server that runs Coolify.")
	}
	if wide {
		return nil
	}
	parts := make([]sqltext.SQL, 0, len(Databases)+2)
	for _, kind := range append([]string{"application", "service"}, Databases...) {
		extra := sqltext.SQL("")
		if kind == "application" {
			extra = " OR r.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)"
		}
		parts = append(parts, `SELECT p.uuid,e.uuid,r.uuid FROM `+sqltext.Ident(ModelOf(kind).Table)+` r JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id WHERE p.team_id=$2 AND r.deleted_at IS NULL AND (
 r.destination_type LIKE '%StandaloneDocker' AND r.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR r.destination_type LIKE '%SwarmDocker' AND r.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1)`+extra+`)`)
	}
	rows, err := c.Tx.QueryContext(c.Ctx, sqltext.Join(parts, " UNION ALL "), res.ID(), c.P.TeamID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var project, environment, uuid string
		if err := rows.Scan(&project, &environment, &uuid); err != nil {
			return err
		}
		if c.P.Allows("write", project, environment, uuid) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return Denied("You need write access on the whole team, or on a resource that already runs on this server, to place resources on it.")
}

// AuthorizeTeam needs the level on the whole team (allowsTeamWide), for
// team-owned records such as tags, keys and S3 storages.
func (c *Call) AuthorizeTeam(level, message string) error {
	if !slices.Contains([]string{"read", "read:sensitive", "deploy", "write", "delete", "root"}, level) {
		panic("unknown level " + level)
	}
	if c.P.Allows(level, "", "", "") {
		return nil
	}
	return Denied(message)
}

// AuthorizeAdmin needs an admin or owner of the token team (isAdminOfTeam).
func (c *Call) AuthorizeAdmin(message string) error {
	if c.P.Admin {
		return nil
	}
	return Denied(message)
}
