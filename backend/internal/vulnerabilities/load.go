package vulnerabilities

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/cryptreader"
	"app/internal/phpvalue"
	"app/internal/sqltext"

	"go.laravel.com/crypt"
)

const (
	morph          = `App\Models\`
	composeAliases = 256
)

// The databases in the order of STANDALONE_DATABASE_MODELS.
type model struct {
	kind, model string
	table       sqltext.SQL
}

var resourceModels = []model{
	{"application", "Application", "applications"},
	{"service", "Service", "services"},
	{"database", "StandalonePostgresql", "standalone_postgresqls"},
	{"database", "StandaloneRedis", "standalone_redis"},
	{"database", "StandaloneMongodb", "standalone_mongodbs"},
	{"database", "StandaloneMysql", "standalone_mysqls"},
	{"database", "StandaloneMariadb", "standalone_mariadbs"},
	{"database", "StandaloneKeydb", "standalone_keydbs"},
	{"database", "StandaloneDragonfly", "standalone_dragonflies"},
	{"database", "StandaloneClickhouse", "standalone_clickhouses"},
	{"database", "StandaloneInfluxdb", "standalone_influxdbs"},
	{"database", "StandaloneSqlite", "standalone_sqlites"},
}

type loader struct {
	ctx   context.Context
	tx    apiwrite.Tx
	crypt *crypt.Encrypter
	team  int64
	now   time.Time
}

type resource struct {
	kind, model                string
	id, team                   int64
	uuid, name                 string
	project, environment, host string
	server                     sql.NullInt64
	scanned                    bool
	image                      string
	app                        *application
	owners                     []*owner
}

// off is the reason why Coolify does not scan the resource.
func (r *resource) off() string {
	switch {
	case !r.scanned:
		return "server"
	case r.app != nil && !r.app.scanned:
		return "application"
	}
	return ""
}

type application struct {
	scanned, rawCompose                  bool
	buildPack, imageName, imageTag       string
	compose, source, overrides           string
	parsingVersion                       string
	customBuildCommand, customRunCommand string
}

// owner is a resource, or a part of a service, that has its own scans.
type owner struct {
	model                 string
	id                    int64
	uuid, name, humanName string
	image                 string
	excluded              bool
	app                   *application
	service               *resource
	scans                 []*scan
}

func (o *owner) displayName() string {
	if o.service != nil && apiwrite.Bool(o.humanName) {
		return o.humanName
	}
	return o.name
}

func (o *owner) isTarget() bool  { return !o.excluded && phpvalue.Filled(o.image) }
func (o *owner) isCompose() bool { return o.app != nil && o.app.buildPack == "dockercompose" }
func (o *owner) isCoolify() bool { return o.id == 0 || o.service != nil && o.service.id == 0 }

type scan struct {
	id                         int64
	uuid, imageRef             string
	errorCode, baseImage       *string
	deployment                 sql.NullInt64
	commit                     string
	summary, candidates        any
	findings                   []finding
	buildsImage                bool
	rescanDays                 int
	databaseBuiltAt, scannedAt *time.Time
	createdAt                  *time.Time
	preview                    bool // The scan of a preview deployment.
	owner                      *owner
}

// resources gives the resources of the team, or the one with the UUID.
func (l *loader) resources(kind, uuid string) ([]*resource, error) {
	var found []*resource
	for _, m := range resourceModels {
		if kind != "" && kind != m.kind {
			continue
		}
		some, err := l.find(m, "p.team_id=$1 AND ($2='' OR r.uuid=$2)", l.team, uuid)
		if err != nil {
			return nil, err
		}
		found = append(found, some...)
		if uuid != "" && len(found) > 0 {
			break
		}
	}
	return found, nil
}

// environmentResources gives the resources of the team in one environment, or every resource of the team when environment is empty.
func (l *loader) environmentResources(environment string) ([]*resource, error) {
	var found []*resource
	for _, m := range resourceModels {
		some, err := l.find(m, "p.team_id=$1 AND ($2='' OR e.uuid=$2)", l.team, environment)
		if err != nil {
			return nil, err
		}
		found = append(found, some...)
	}
	return found, nil
}

// find reads the resources of one model.
func (l *loader) find(m model, where sqltext.SQL, args ...any) ([]*resource, error) {
	columns, join, server := sqltext.SQL("r.image,NULL::text"), sqltext.SQL(""), sqltext.SQL("NULL::bigint")
	switch m.kind {
	case "application":
		columns = `NULL,jsonb_build_array(COALESCE(a.is_image_scan_enabled,false),COALESCE(a.is_raw_compose_deployment_enabled,false),
 r.build_pack,r.docker_registry_image_name,r.docker_registry_image_tag,CASE WHEN r.build_pack='dockercompose' THEN r.docker_compose END,
 CASE WHEN r.build_pack='dockercompose' THEN r.docker_compose_raw END,r.docker_compose_image_overrides::text,r.compose_parsing_version,
 r.docker_compose_custom_build_command,r.docker_compose_custom_start_command)`
		join = "LEFT JOIN application_settings a ON a.application_id=r.id"
	case "service":
		columns, server = "NULL,NULL::text", "r.server_id"
	}
	var found []*resource
	rows, err := l.tx.QueryContext(l.ctx, `
 SELECT r.id,p.team_id,r.uuid,COALESCE(r.name,''),p.uuid,e.uuid,COALESCE(s.uuid,''),s.id,COALESCE(t.is_image_scan_enabled,false),`+columns+`
 FROM `+m.table+` r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
 LEFT JOIN servers ds ON ds.id=COALESCE(d.server_id,w.server_id) AND ds.deleted_at IS NULL
 LEFT JOIN servers s ON s.id=COALESCE(ds.id,`+server+`) AND s.deleted_at IS NULL
 LEFT JOIN server_settings t ON t.server_id=s.id `+join+`
 WHERE `+where+` AND r.deleted_at IS NULL ORDER BY r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r := &resource{kind: m.kind, model: m.model}
		var image sql.NullString
		var app []byte
		if err := rows.Scan(&r.id, &r.team, &r.uuid, &r.name, &r.project, &r.environment, &r.host, &r.server, &r.scanned, &image, &app); err != nil {
			return nil, err
		}
		r.image = image.String
		if app != nil {
			if r.app, err = readApplication(app); err != nil {
				return nil, err
			}
		}
		found = append(found, r)
	}
	return found, rows.Err()
}

func readApplication(raw []byte) (*application, error) {
	decoded, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, err
	}
	text := func(i int) string { return apiwrite.String(decoded.([]any)[i]) }
	return &application{
		scanned: text(0) == "1", rawCompose: text(1) == "1", buildPack: text(2), imageName: text(3), imageTag: text(4),
		compose: text(5), source: text(6), overrides: text(7), parsingVersion: text(8), customBuildCommand: text(9), customRunCommand: text(10),
	}, nil
}

// owners fills the owners and their current scans. It skips resources without scanning.
func (l *loader) owners(resources []*resource, withFindings bool) error {
	scanned := slices.DeleteFunc(slices.Clone(resources), func(r *resource) bool { return r.off() != "" })
	if err := l.parts(scanned); err != nil {
		return err
	}
	owners := map[string]*owner{}
	ids := map[string][]int64{}
	for _, r := range scanned {
		for _, o := range r.owners {
			owners[fmt.Sprint(o.model, ":", o.id)] = o
			ids[o.model] = append(ids[o.model], o.id)
		}
	}
	for model, ids := range ids {
		if err := l.scans(model, ids, owners, withFindings); err != nil {
			return err
		}
	}
	return nil
}

// parts fills the owners: the applications and databases of a service, else the resource itself.
func (l *loader) parts(resources []*resource) error {
	services := map[int64]*resource{}
	var serviceIDs []int64
	for _, r := range resources {
		if r.kind == "service" {
			services[r.id] = r
			serviceIDs = append(serviceIDs, r.id)
		} else {
			r.owners = append(r.owners, &owner{model: r.model, id: r.id, uuid: r.uuid, name: r.name, image: r.image, app: r.app})
		}
	}
	for _, part := range []struct {
		model string
		table sqltext.SQL
	}{{"ServiceApplication", "service_applications"}, {"ServiceDatabase", "service_databases"}} {
		if len(serviceIDs) == 0 {
			break
		}
		rows, err := l.tx.QueryContext(l.ctx, `SELECT service_id,id,uuid,COALESCE(name,''),COALESCE(human_name,''),COALESCE(image,''),COALESCE(exclude_from_status,false)
 FROM `+part.table+` WHERE service_id=ANY($1) AND deleted_at IS NULL ORDER BY id`, serviceIDs)
		if err != nil {
			return err
		}
		for rows.Next() {
			o := &owner{model: part.model}
			var service int64
			if err := rows.Scan(&service, &o.id, &o.uuid, &o.name, &o.humanName, &o.image, &o.excluded); err != nil {
				rows.Close()
				return err
			}
			o.service = services[service]
			o.service.owners = append(o.service.owners, o)
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}

const (
	latestScans = `
 WITH latest AS (
  SELECT resource_id,id,deployment_queue_id FROM (SELECT i.resource_id,i.id,i.deployment_queue_id,row_number() OVER (PARTITION BY i.resource_id
  ORDER BY CASE WHEN i.deployment_queue_id IS NULL THEN 1 WHEN q.status='finished' THEN 0 ELSE 2 END,
  i.deployment_queue_id DESC,i.scanned_at DESC,i.id DESC) AS place FROM image_scans i
  LEFT JOIN application_deployment_queues q ON q.id=i.deployment_queue_id
  WHERE i.resource_type=$1 AND i.resource_id=ANY($2) AND i.status='completed' AND (i.deployment_queue_id IS NULL OR q.pull_request_id=0)) ranked WHERE place=1)`
	scanDetails = ",i.findings,i.candidates"
	scanColumns = ` SELECT i.resource_id,i.id,i.uuid,i.image_ref,i.error_code,i.base_image_ref,i.deployment_queue_id,COALESCE(q.commit,''),i.summary,
 i.builds_image,COALESCE(t.image_rescan_days,0),i.grype_db_built_at,i.scanned_at,i.created_at,COALESCE(q.pull_request_id,0)<>0`
	scanJoins = ` LEFT JOIN application_deployment_queues q ON q.id=i.deployment_queue_id
 LEFT JOIN servers s ON s.id=i.server_id AND s.deleted_at IS NULL LEFT JOIN server_settings t ON t.server_id=s.id`
)

// scans loads the latest completed scan of each owner, or all scans of its latest deployment.
func (l *loader) scans(model string, ids []int64, owners map[string]*owner, withFindings bool) error {
	details := sqltext.SQL(",NULL::text,NULL::text")
	if withFindings {
		details = scanDetails
	}
	rows, err := l.tx.QueryContext(l.ctx, latestScans+scanColumns+details+` FROM latest l
 JOIN image_scans i ON i.id=l.id OR i.resource_type=$1 AND i.resource_id=l.resource_id AND i.deployment_queue_id=l.deployment_queue_id AND i.status='completed'`+
		scanJoins+` ORDER BY i.scanned_at DESC,i.id DESC`, morph+model, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		s, id, err := readScan(rows)
		if err != nil {
			return err
		}
		s.owner = owners[fmt.Sprint(model, ":", id)]
		s.owner.scans = append(s.owner.scans, s)
	}
	return rows.Err()
}

func readScan(row interface{ Scan(...any) error }) (s *scan, owner int64, err error) {
	s = &scan{}
	var summary, findings, candidates []byte
	if err = row.Scan(&owner, &s.id, &s.uuid, &s.imageRef, &s.errorCode, &s.baseImage, &s.deployment, &s.commit, &summary,
		&s.buildsImage, &s.rescanDays, &s.databaseBuiltAt, &s.scannedAt, &s.createdAt, &s.preview, &findings, &candidates); err != nil {
		return nil, 0, err
	}
	if s.summary, err = decode(summary); err != nil {
		return nil, 0, err
	}
	if s.candidates, err = decode(candidates); err != nil {
		return nil, 0, err
	}
	s.findings, err = readFindings(findings)
	return s, owner, err
}

func decode(raw []byte) (any, error) {
	if raw == nil {
		return nil, nil
	}
	return apiwrite.Decode(raw)
}

func (l *loader) relevance(r *resource, o *owner) (relevance, error) {
	rules := relevance{now: l.now}
	app := int64(-1)
	if o.app != nil {
		app = o.id
	}
	// The setting of the smallest scope wins.
	err := l.tx.QueryRowContext(l.ctx, `
 SELECT count_medium FROM image_scan_policies WHERE count_medium IS NOT NULL AND (
 id=(SELECT id FROM image_scan_policies WHERE scope_type IS NULL ORDER BY id LIMIT 1) OR scope_type='App\Models\Team' AND scope_id=$1
 OR scope_type='App\Models\Server' AND scope_id=$2 OR scope_type='App\Models\Application' AND scope_id=$3)
 ORDER BY CASE scope_type WHEN 'App\Models\Application' THEN 0 WHEN 'App\Models\Server' THEN 1 WHEN 'App\Models\Team' THEN 2 ELSE 3 END LIMIT 1`,
		r.team, r.server, app).Scan(&rules.countMedium)
	if err != nil && err != sql.ErrNoRows {
		return rules, err
	}
	rows, err := l.tx.QueryContext(l.ctx, `
 SELECT COALESCE(vulnerability_id,''),COALESCE(package,''),reason,resource_type IS NULL,expires_at,created_at FROM image_scan_ignores
 WHERE team_id=$1 AND (expires_at IS NULL OR expires_at>$4) AND (resource_type IS NULL OR resource_type=$2 AND resource_id=$3)
 ORDER BY id`, r.team, morph+o.model, o.id, l.now.UTC().Format(time.DateTime))
	if err != nil {
		return rules, err
	}
	defer rows.Close()
	for rows.Next() {
		var i ignore
		if err := rows.Scan(&i.id, &i.pkg, &i.reason, &i.teamWide, &i.expires, &i.made); err != nil {
			return rules, err
		}
		i.id = strings.ToLower(phpvalue.Trim(i.id))
		rules.ignores = append(rules.ignores, i)
	}
	return rules, rows.Err()
}

// variables gives the production values of the keys.
func (l *loader) variables(model string, id int64, keys []string) (map[string]string, error) {
	values := map[string]string{}
	if len(keys) == 0 {
		return values, nil
	}
	rows, err := l.tx.QueryContext(l.ctx, `SELECT key,COALESCE(value,'') FROM environment_variables
 WHERE resourceable_type=$1 AND resourceable_id=$2 AND NOT is_preview AND key=ANY($3) ORDER BY id`, morph+model, id, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		if value != "" {
			if value, err = cryptreader.SerializedString(l.crypt, value); err != nil {
				return nil, err
			}
		}
		values[key] = compose.WithoutEdgeLineBreaks(value)
	}
	return values, rows.Err()
}

func (l *loader) runsOtherImage(s *scan) (bool, error) {
	app := s.owner.app
	switch {
	case app == nil:
		image, err := l.configuredImage(s.owner)
		return !runsImage(image, s.imageRef), err
	case app.buildPack == "dockercompose":
		return false, nil
	case app.buildPack == "dockerimage":
		return !runsImage(app.registryImage(), s.imageRef), nil
	}
	var deployed sql.NullString
	err := l.tx.QueryRowContext(l.ctx, `SELECT commit FROM application_deployment_queues WHERE application_id=$1 AND pull_request_id=0 AND status='finished'
 ORDER BY id DESC LIMIT 1`, fmt.Sprint(s.owner.id)).Scan(&deployed)
	if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	current, scanned := usableCommit(deployed.String), usableCommit(s.commit)
	if scanned == "" {
		if image, err := parseImage(s.imageRef); err == nil {
			scanned = image.tag
		}
	}
	return current != "" && scanned != "" && scanned != "latest" && !strings.HasPrefix(current, scanned) && !strings.HasPrefix(scanned, current), nil
}

func usableCommit(commit string) string {
	if commit = phpvalue.Trim(commit); commit == "HEAD" {
		return ""
	}
	return commit
}

func (a *application) registryImage() string {
	name, tag := phpvalue.Trim(a.imageName), phpvalue.Trim(a.imageTag)
	if name == "" {
		return ""
	}
	if !apiwrite.Bool(tag) {
		tag = "latest"
	}
	if digest, found := strings.CutPrefix(tag, "sha256-"); found {
		return name + "@sha256:" + digest
	}
	return name + ":" + tag
}

func (l *loader) configuredImage(o *owner) (string, error) {
	image := phpvalue.Trim(o.image)
	if o.service == nil || !strings.Contains(image, "$") {
		return image, nil
	}
	values, err := l.variables("Service", o.service.id, variableKeys(image))
	if err != nil {
		return "", err
	}
	if resolved, ok := interpolate(image, values); ok {
		return resolved, nil
	}
	return image, nil
}

type serviceImage struct{ service, image string }

func serviceImages(document any) ([]serviceImage, bool) {
	root, _ := document.(*php.Array)
	services, ok := root.Get("services").(*php.Array)
	if !ok {
		return nil, false
	}
	var images []serviceImage
	for _, key := range services.Keys() {
		service, _ := services.Get(key).(*php.Array)
		if image, ok := service.Get("image").(string); ok && phpvalue.Filled(image) {
			images = append(images, serviceImage{php.String(key), image})
		}
	}
	return images, true
}

// uncheckedImages counts the images of a Compose application that its latest deployment did not scan.
func (l *loader) uncheckedImages(o *owner) (int, error) {
	unchecked, err := l.uncheckedServices(o)
	return len(unchecked), err
}

// serviceNames is ResourceScans::composeServiceNames(): the first service of each image name, in the order of the file.
func serviceNames(images []serviceImage) (first []serviceImage, byImage map[string]string) {
	byImage = map[string]string{}
	for _, i := range images {
		if name := bareName(i.image); byImage[name] == "" {
			byImage[name] = i.service
			first = append(first, i)
		}
	}
	return first, byImage
}

// uncheckedServices is ResourceScans::uncheckedComposeRefs(). The service is "" for an image that the Compose file does not name.
func (l *loader) uncheckedServices(o *owner) (unchecked []serviceImage, err error) {
	if !o.isCompose() {
		return nil, nil
	}
	images, err := l.composeServices(o)
	if err != nil {
		return nil, err
	}
	first, byImage := serviceNames(images)
	seen := map[string]bool{}
	for _, s := range o.scans {
		seen[bareName(s.imageRef)] = true
	}
	if len(o.scans) > 0 && o.scans[0].deployment.Valid {
		rows, err := l.tx.QueryContext(l.ctx, `SELECT image_ref FROM image_scans
 WHERE resource_type=$1 AND resource_id=$2 AND deployment_queue_id=$3 AND status<>'completed' ORDER BY id`, morph+o.model, o.id, o.scans[0].deployment.Int64)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var ref string
			if err := rows.Scan(&ref); err != nil {
				return nil, err
			}
			seen[bareName(ref)] = true
			unchecked = append(unchecked, serviceImage{byImage[bareName(ref)], ref})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	for _, i := range first {
		if !seen[bareName(i.image)] {
			unchecked = append(unchecked, i)
		}
	}
	return unchecked, nil
}

// composeImages gives the images of the stored Compose file that have a value for each variable.
func (l *loader) composeImages(o *owner) (refs []string, err error) {
	images, err := l.composeServices(o)
	for _, i := range images {
		refs = append(refs, i.image)
	}
	return refs, err
}

// composeServices is composeImages with the name of each service.
func (l *loader) composeServices(o *owner) (resolved []serviceImage, err error) {
	text := o.app.compose
	if !apiwrite.Bool(text) {
		text = o.app.source
	}
	document, _ := yaml.Parse(text, composeAliases)
	images, _ := serviceImages(document)
	var keys []string
	for _, i := range images {
		keys = append(keys, variableKeys(i.image)...)
	}
	values, err := l.variables(o.model, o.id, keys)
	if err != nil {
		return nil, err
	}
	for _, i := range images {
		ref, _ := interpolate(i.image, values)
		if ref = phpvalue.Trim(ref); ref != "" && !strings.Contains(ref, "$") {
			resolved = append(resolved, serviceImage{i.service, ref})
		}
	}
	return resolved, nil
}

// updateBlocked is UpdateResourceImage::blockedReason() for a Compose application.
func (l *loader) updateBlocked(s *scan) (bool, error) {
	reason, err := l.composeBlocked(s)
	return reason != "", err
}

// idsBeforeForcedRebuild gives the findings that a rebuild without cache did not remove.
func (l *loader) idsBeforeForcedRebuild(s *scan) (map[string]bool, error) {
	survived := map[string]bool{}
	read := func(where sqltext.SQL, id int64) (int64, []finding, error) {
		var raw []byte
		err := l.tx.QueryRowContext(l.ctx, `SELECT i.id,i.findings FROM image_scans i LEFT JOIN application_deployment_queues q ON q.id=i.deployment_queue_id
 WHERE i.resource_type=$1 AND i.resource_id=$2 AND i.status='completed' AND i.id`+where+` ORDER BY i.id DESC LIMIT 1`, morph+s.owner.model, s.owner.id, id).Scan(&id, &raw)
		if err != nil {
			return 0, nil, err
		}
		found, err := readFindings(raw)
		return id, found, err
	}
	rebuilt, after, err := read(`<=$3 AND q.pull_request_id=0 AND q.force_rebuild`, s.id)
	if err == nil {
		var before []finding
		if _, before, err = read(`<$3 AND (i.deployment_queue_id IS NULL OR q.pull_request_id=0)`, rebuilt); err == nil {
			old := map[string]bool{}
			for _, f := range before {
				for _, id := range f.ids() {
					old[id] = true
				}
			}
			for _, f := range after {
				if ids := f.ids(); slices.ContainsFunc(ids, func(id string) bool { return old[id] }) {
					for _, id := range ids {
						survived[id] = true
					}
				}
			}
		}
	}
	if err == sql.ErrNoRows {
		err = nil
	}
	return survived, err
}
