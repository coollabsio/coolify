package apiwritedatabases

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/databaseops"
)

var wordStart = regexp.MustCompile(`([a-z])([A-Z])`)

// kindOf is the snake case name of a model class.
func kindOf(class string) string {
	return strings.ToLower(wordStart.ReplaceAllString(strings.TrimPrefix(class, `App\Models\`), "${1}_$2"))
}

// connectedApplications is connectedApplicationNames() of a SQLite database.
// connected can be true without names.
func connectedApplications(c *apiwrite.Call, database *apiwrite.Resource) (names []string, connected bool, err error) {
	add := func(rec *apiwrite.Record) {
		connected = true
		if rec == nil {
			return
		}
		if name := rec.Text("name"); !apiwrite.Blank(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	mounts, err := c.List("local_persistent_volume", "id", "standalone_sqlite_id=$1", database.ID())
	if err != nil {
		return nil, false, err
	}
	for _, mount := range mounts {
		owner, err := c.List(kindOf(mount.Text("resource_type")), "id", "id=$1", mount.Raw("resource_id"))
		if err != nil {
			return nil, false, err
		}
		add(append(owner, nil)[0])
	}

	server, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, false, err
	}
	volumes, err := c.List("local_persistent_volume", "id", "resource_type=$1 AND resource_id=$2 AND host_path IS NULL", database.Model.Class, database.ID())
	if err != nil {
		return nil, false, err
	}
	// An application of another project of the team can mount the volume too.
	applications, err := c.List("application", "id", `build_pack='dockercompose' AND environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1)
 AND (destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$2)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$2))`, c.P.TeamID, server)
	if err != nil {
		return nil, false, err
	}
	for _, application := range applications {
		external := compose.ExternalVolumeNames(application.Text("docker_compose_raw"))
		if slices.ContainsFunc(volumes, func(volume *apiwrite.Record) bool { return slices.Contains(external, volume.Text("name")) }) {
			add(application)
		}
	}
	return names, connected, nil
}
