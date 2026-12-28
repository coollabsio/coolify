package databases

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/databaseops"
	"app/internal/phpvalue"
	"app/models"
)

var wordStart = regexp.MustCompile(`([a-z])([A-Z])`)

// kindOf is the snake case name of a model class.
func kindOf(class string) string {
	return strings.ToLower(wordStart.ReplaceAllString(strings.TrimPrefix(class, `App\Models\`), "${1}_$2"))
}

// ConnectedApplications is connectedApplicationNames() of a SQLite database. visible tells whether the user can see an
// application: the others have no name. connected can be true without names.
func ConnectedApplications(c *apiwrite.Call, database *apiwrite.Resource, visible func(*apiwrite.Record) (bool, error)) (names []string, connected bool, err error) {
	add := func(name string) {
		connected = true
		if !apiwrite.Blank(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	addVisible := func(application *apiwrite.Record) error {
		seen, err := visible(application)
		if err != nil {
			return err
		}
		if seen {
			add(application.Text("name"))
		} else {
			add("another application")
		}
		return nil
	}
	mounts, err := models.List[models.LocalPersistentVolume](c.Ctx, "id", "standalone_sqlite_id=$1", database.ID())
	if err != nil {
		return nil, false, err
	}
	for _, mount := range mounts {
		owner, err := c.List(kindOf(phpvalue.OrEmpty(mount.ResourceType)), "id", "id=$1", mount.ResourceID)
		if err != nil {
			return nil, false, err
		}
		if len(owner) == 0 {
			add("")
		} else if err := addVisible(owner[0]); err != nil {
			return nil, false, err
		}
	}

	server, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, false, err
	}
	volumes, err := models.List[models.LocalPersistentVolume](c.Ctx, "id", "resource_type=$1 AND resource_id=$2 AND host_path IS NULL", database.Model.Class, database.ID())
	if err != nil {
		return nil, false, err
	}
	// An application of another project of the team can mount the volume too.
	applications, err := models.ListOwnedRecords[models.Application](c.Unit, c.P.TeamID, "id", `build_pack='dockercompose'
 AND (destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$2)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$2))`, server)
	if err != nil {
		return nil, false, err
	}
	for _, application := range applications {
		external := compose.ExternalVolumeNames(application.Text("docker_compose_raw"))
		if slices.ContainsFunc(volumes, func(volume *models.LocalPersistentVolume) bool { return slices.Contains(external, volume.Name) }) {
			if err := addVisible(application); err != nil {
				return nil, false, err
			}
		}
	}
	return names, connected, nil
}
