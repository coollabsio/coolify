package registrylogins

import (
	"fmt"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/servers"
	"app/internal/serverstate"
	"app/models"
)

var (
	controls    = regexp.MustCompile(`[\x00-\x1F\x7F]`)
	htmlSpecial = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
)

// User is a resource that pulls or pushes an image of a registry.
type User struct {
	registry string
	row      *apiwrite.Map
}

func newUser(by *By, image, label, name, path, project, environment, uuid string) User {
	var link any
	if project != "" {
		link = by.URL("/project/" + project + "/environment/" + environment + "/" + path + "/" + uuid)
	}
	return User{fromImage(image), apiwrite.M("type", label, "name", name, "link", link)}
}

// users is DockerRegistryLogins::usersOf() without the builds.
func users(u *apiwrite.Unit, by *By, server int64) ([]User, error) {
	const onServer = `(r.destination_type='App\Models\StandaloneDocker' AND r.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR r.destination_type='App\Models\SwarmDocker' AND r.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1))`
	var parts []string
	add := func(label, path, image, item, from, where string) {
		parts = append(parts, fmt.Sprintf(`SELECT %d AS position,'%s','%s',r.id AS id,%s,r.name,r.uuid,COALESCE(p.uuid,''),COALESCE(e.uuid,''),%s FROM %s
 LEFT JOIN environments e ON e.id=r.environment_id LEFT JOIN projects p ON p.id=e.project_id WHERE r.deleted_at IS NULL AND %s`,
			len(parts), label, path, image, item, from, where))
	}
	const none = "0 AS part,0 AS item"
	add("Application", "application", "r.docker_registry_image_name", none, "applications r", onServer)
	add("Application", "application", "r.docker_registry_image_name", none, "applications r", "r.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)")
	for _, kind := range apiwrite.Databases {
		where := onServer
		if kind == "standalone_postgresql" {
			where += " AND r.id<>0" // The database of the instance.
		}
		add("Database", "database", "r.image", none, apiwrite.ModelOf(kind).Table+" r", where)
	}
	add("Service", "service", "i.image", "i.part,i.id", `services r JOIN (SELECT 0 AS part,id,service_id,image FROM service_applications WHERE deleted_at IS NULL
 UNION ALL SELECT 1,id,service_id,image FROM service_databases WHERE deleted_at IS NULL) i ON i.service_id=r.id`, "r.server_id=$1")

	rows, err := u.Tx.QueryContext(u.Ctx, strings.Join(parts, " UNION ALL ")+" ORDER BY position,id,part,item", server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []User
	seen := map[[2]string]bool{} // A service is listed once per registry.
	for rows.Next() {
		var position, id, part, item int64
		var label, path, name, uuid, project, environment string
		var image *string
		if err := rows.Scan(&position, &label, &path, &id, &image, &name, &uuid, &project, &environment, &part, &item); err != nil {
			return nil, err
		}
		if image == nil || !servers.InGrants(by.Principal, project, environment, uuid) {
			continue
		}
		if label != "Application" { // BaseModel::image() is sanitize_string().
			*image = controls.ReplaceAllString(htmlSpecial.Replace(apiwrite.StripTags(*image)), "")
		}
		if apiwrite.Blank(*image) {
			continue
		}
		found := newUser(by, *image, label, name, path, project, environment, uuid)
		if key := [2]string{found.registry, uuid}; label == "Service" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		list = append(list, found)
	}
	return list, rows.Err()
}

// buildUsers is applicationsBuiltOnBuildServers(): a build server builds and pushes
// for any application of its team, because a deployment picks a random build server.
func buildUsers(u *apiwrite.Unit, by *By, server *serverstate.Server) ([]User, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT a.docker_registry_image_name,a.name,a.uuid,p.uuid,e.uuid,s.id,COALESCE(t.is_build_server_enabled,false)
 FROM applications a JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN application_settings t ON t.application_id=a.id
 LEFT JOIN standalone_dockers d ON a.destination_type='App\Models\StandaloneDocker' AND d.id=a.destination_id
 LEFT JOIN swarm_dockers w ON a.destination_type='App\Models\SwarmDocker' AND w.id=a.destination_id
 JOIN servers s ON s.id=COALESCE(d.server_id,w.server_id) AND s.deleted_at IS NULL
 WHERE a.deleted_at IS NULL AND p.team_id=$1 AND a.docker_registry_image_name<>'' AND a.build_pack NOT IN ('dockerimage','dockercompose') AND s.id<>$2
 ORDER BY a.name`, server.TeamID, server.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type candidate struct {
		user   User
		server int64
		wanted bool
	}
	var candidates []candidate
	for rows.Next() {
		var image, name, uuid, project, environment string
		var found candidate
		if err := rows.Scan(&image, &name, &uuid, &project, &environment, &found.server, &found.wanted); err != nil {
			return nil, err
		}
		if servers.InGrants(by.Principal, project, environment, uuid) {
			found.user = newUser(by, image, "Build", name, "application", project, environment, uuid)
			candidates = append(candidates, found)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	var list []User
	builds := map[int64]bool{} // The servers that can build themselves.
	for _, found := range candidates {
		if _, known := builds[found.server]; !known {
			settings, err := models.SettingsOf(u.Ctx, found.server)
			if err != nil {
				return nil, err
			}
			builds[found.server] = settings.EffectiveRole() != "deployment"
		}
		if found.wanted || !builds[found.server] {
			list = append(list, found.user)
		}
	}
	return list, nil
}
