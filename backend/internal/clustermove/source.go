package clustermove

import (
	"database/sql"
	"errors"
	"sort"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/models"
)

var databaseClasses = map[string]string{
	`App\Models\StandalonePostgresql`: "standalone_postgresql",
	`App\Models\StandaloneMysql`:      "standalone_mysql",
	`App\Models\StandaloneMariadb`:    "standalone_mariadb",
	`App\Models\StandaloneMongodb`:    "standalone_mongodb",
	`App\Models\StandaloneRedis`:      "standalone_redis",
	`App\Models\StandaloneKeydb`:      "standalone_keydb",
	`App\Models\StandaloneDragonfly`:  "standalone_dragonfly",
	`App\Models\StandaloneClickhouse`: "standalone_clickhouse",
}

// KindOfClass maps a PHP morph class to the kind of internal/apiwrite.
func KindOfClass(class string) (string, bool) { return kindOfClass(class) }

// kindOfClass maps a PHP morph class to the kind of internal/apiwrite.
func kindOfClass(class string) (string, bool) {
	switch class {
	case `App\Models\Application`:
		return "application", true
	case `App\Models\Service`:
		return "service", true
	}
	if kind, ok := databaseClasses[class]; ok {
		return kind, true
	}
	// A database class is also accepted in its short form.
	for _, kind := range databaseClasses {
		if class == kind || class == "App\\Models\\"+camel(kind) {
			return kind, true
		}
	}
	return "", false
}

func classOfKind(kind string) string {
	if class, ok := map[string]string{"application": `App\Models\Application`, "service": `App\Models\Service`}[kind]; ok {
		return class
	}
	for class, database := range databaseClasses {
		if database == kind {
			return class
		}
	}
	return apiwrite.ModelOf(kind).Class
}

func camel(kind string) string {
	parts := strings.Split(kind, "_")
	for i, part := range parts {
		if part != "" {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return strings.Join(parts, "")
}

func sourceKind(source *apiwrite.Record) string {
	if source == nil {
		return ""
	}
	return source.Model.Type
}

func isStackSource(source *apiwrite.Record) bool {
	return source != nil && (source.Model.Type == "service" || (source.Model.Type == "application" && source.Text("build_pack") == "dockercompose"))
}

// firstRecord is $query->orderBy($order)->first() as a record.
func firstRecord(u *apiwrite.Unit, kind, where string, args ...any) (*apiwrite.Record, error) {
	list, err := u.List(kind, "id", where, args...)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

// loadSource reads a v4 resource by its class and ID. trashed also reads a deleted row.
func loadSource(u *apiwrite.Unit, class string, id int64, trashed bool) (*apiwrite.Record, error) {
	kind, ok := kindOfClass(class)
	if !ok {
		return nil, nil
	}
	if trashed {
		list, err := u.ListTrashed(kind, "id", "id=$1", id)
		if err != nil || len(list) == 0 {
			return nil, err
		}
		return list[0], nil
	}
	return firstRecord(u, kind, "id=$1", id)
}

// sourceOfMove reads the v4 resource of a move, also when it is in the trash.
func sourceOfMove(u *apiwrite.Unit, move *models.ClusterMove) (*apiwrite.Record, error) {
	return loadSource(u, move.SourceType, move.SourceID, true)
}

// teamOfSource gives the team of a v4 resource.
func teamOfSource(u *apiwrite.Unit, source *apiwrite.Record) (int64, error) {
	var team int64
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`, source.Raw("environment_id")).Scan(&team)
	return team, err
}

// destinationServer reads the v4 server of a resource: the server_id of a service, or the server of its destination.
func destinationServer(u *apiwrite.Unit, source *apiwrite.Record) (*models.Server, error) {
	var serverID int64
	if source.Model.Type == "service" {
		if source.Raw("server_id") == nil {
			return nil, nil
		}
		serverID = apiwrite.Int(source.Raw("server_id"))
	} else {
		destType := source.Text("destination_type")
		if destType == "" || source.Raw("destination_id") == nil {
			return nil, nil
		}
		err := u.Tx.QueryRowContext(u.Ctx, "SELECT server_id FROM "+apiwrite.Destination(destType).Table+" WHERE id=$1", source.Raw("destination_id")).Scan(&serverID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	return models.First[models.Server](u.Ctx, "", "id=$1", serverID)
}

// dataSources are the persistent volumes and directory mounts that the move copies.
func dataSources(u *apiwrite.Unit, source *apiwrite.Record) ([]clustermovedata.VolumeSource, error) {
	list := []clustermovedata.VolumeSource{}
	volumes, err := models.List[models.LocalPersistentVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2", source.Model.Class, source.ID())
	if err != nil {
		return nil, err
	}
	for _, volume := range volumes {
		src := volume.Name
		host := volume.HostPath != nil && strings.TrimSpace(*volume.HostPath) != ""
		if host {
			src = strings.TrimSpace(*volume.HostPath)
		}
		list = append(list, clustermovedata.VolumeSource{Name: volume.Name, Source: src, HostPath: host, MountPath: volume.MountPath})
	}
	directories, err := models.List[models.LocalFileVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2 AND is_directory", source.Model.Class, source.ID())
	if err != nil {
		return nil, err
	}
	for _, directory := range directories {
		mountPath := ""
		if directory.MountPath != nil {
			mountPath = *directory.MountPath
		}
		name := baseName(mountPath)
		if name == "" {
			name = "data"
		}
		list = append(list, clustermovedata.VolumeSource{Name: name, Source: directory.FsPath, HostPath: true, MountPath: mountPath})
	}
	return list, nil
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func baseName(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// applicationRoutes are the routes of a v4 application from its fqdn, without generated sslip.io domains.
func applicationRoutes(u *apiwrite.Unit, source *apiwrite.Record, server *models.Server) ([]Route, error) {
	port := int64(80)
	if source.Model.Type == "application" && source.Text("build_pack") != "dockercompose" {
		settings, err := firstRecord(u, "application_setting", "application_id=$1", source.ID())
		if err != nil {
			return nil, err
		}
		if settings != nil && apiwrite.Bool(settings.Get("is_static")) {
			port = 80
		} else {
			exposed := strings.Split(apiwrite.String(source.Get("ports_exposes")), ",")
			for _, item := range exposed {
				if value := atoiPositive(item); value > 0 {
					port = value
					break
				}
			}
		}
	}
	return urlRoutes(source.Text("fqdn"), server, int(port), overridesOf(source), noindexOf(source)), nil
}

func atoiPositive(text string) int64 {
	text = strings.TrimSpace(text)
	var n int64
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int64(r-'0')
	}
	return n
}

// hashToStrings sorts and dedupes a string list for stable output.
func sortedUnique(list []string) []string {
	out := append([]string{}, list...)
	sort.Strings(out)
	unique := out[:0]
	for _, item := range out {
		if len(unique) == 0 || unique[len(unique)-1] != item {
			unique = append(unique, item)
		}
	}
	return unique
}

// decodeJSON decodes a JSON value of a column or an encrypted secret.
func decodeJSON(raw []byte) any {
	value, _ := apiwrite.Decode(raw)
	return value
}
