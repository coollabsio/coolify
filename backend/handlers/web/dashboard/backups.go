package dashboard

import (
	"cmp"
	"database/sql"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/schedule"
	"app/internal/sqltext"
	"app/internal/teamresources"
	"app/internal/webauth"
	"app/internal/webshell"
)

// coverage is App\Enums\BackupCoverageStatus. The order is the urgency.
type coverage int

const (
	backupFailing coverage = iota
	backupStale
	backupUploadFailing
	backupNotCovered
	backupDisabled
	backupLocalOnly
	backupPending
	backupHealthy
)

var coverages = []struct{ value, label, badge, attention string }{
	{"failing", "Failing", "error", "The last backup failed"},
	{"stale", "Overdue", "warning", "The backup is overdue"},
	{"upload_failing", "Upload failed", "warning", "The upload of the backup to S3 failed"},
	{"not_covered", "No backup", "warning", "The database has no backup schedule"},
	{"disabled", "Disabled", "neutral", ""},
	{"local_only", "Local only", "neutral", ""},
	{"pending", "Awaiting first backup", "neutral", ""},
	{"healthy", "Healthy", "success", ""},
}

var engineNames = map[string]string{"postgresql": "PostgreSQL", "postgres": "PostgreSQL", "postgis": "PostgreSQL", "redis": "Redis", "mongodb": "MongoDB",
	"mongo": "MongoDB", "mysql": "MySQL", "mariadb": "MariaDB", "keydb": "KeyDB", "dragonfly": "Dragonfly", "clickhouse": "ClickHouse", "influxdb": "InfluxDB",
	"cassandra": "Cassandra", "sqlite": "SQLite"}

// engineName is TeamBackups::engineName() for a type like standalone-postgresql.
func engineName(kind string) string {
	engine := strings.TrimPrefix(kind, "standalone-")
	engine = engine[strings.LastIndex(engine, "/")+1:]
	if name, ok := engineNames[engine]; ok {
		return name
	}
	return apiwrite.Headline(engine)
}

// schedule is a backup schedule of a database or of a storage.
type backupSchedule struct {
	id                int64
	database, enabled bool
	s3, dumpAll       bool
	databases         *string
	frequency         string
	missingDays       int64
	created           sql.NullTime
}

// backupRuns are the executions of one name in a schedule.
type backupRuns struct {
	name             string
	latest, finished int64
	status           string
	uploaded         sql.NullBool
	lastSuccess      sql.NullTime
}

type scheduleRuns struct {
	at     sql.NullTime
	status *string
	names  []*backupRuns
}

type backupRow struct {
	key, name, typeLabel string
	// resource gives the place and the logo. A database of a service has no logo.
	resource           *teamresources.Resource
	logo               bool
	server             *backupServer
	schedules, enabled int
	lastSuccess        sql.NullTime
	lastStatus         *string
	s3                 bool
	status             coverage
	url                string
}

type backupServer struct {
	id                   int64
	uuid, name, timezone string
	transferred          bool
}

func later(a, b sql.NullTime) sql.NullTime {
	if !a.Valid || b.Valid && b.Time.After(a.Time) {
		return b
	}
	return a
}

// runsOf is TeamBackups::runs(). nameColumn is empty for storages.
func runsOf(c *webauth.Context, table, foreign, nameColumn sqltext.SQL, ids []int64) (map[int64]*scheduleRuns, error) {
	name := sqltext.SQL("''")
	if nameColumn != "" {
		name = "COALESCE(" + nameColumn + ",'')"
	}
	out := map[int64]*scheduleRuns{}
	latest := map[int64]int64{}
	err := webshell.Rows(c, `WITH a AS (SELECT `+foreign+` AS schedule,`+name+` AS name,max(id) AS latest,max(id) FILTER (WHERE status IN ('success','failed')) AS finished,
 max(created_at) FILTER (WHERE status='success') AS success FROM `+table+` WHERE `+foreign+`=ANY($1) GROUP BY 1,2)
 SELECT a.schedule,a.name,a.latest,COALESCE(a.finished,0),a.success,l.status,l.created_at,COALESCE(f.status,''),f.s3_uploaded
 FROM a JOIN `+table+` l ON l.id=a.latest LEFT JOIN `+table+` f ON f.id=a.finished ORDER BY a.schedule,a.latest DESC`, func(rows *sql.Rows) error {
		var schedule int64
		var status *string
		var at sql.NullTime
		run := &backupRuns{}
		if err := rows.Scan(&schedule, &run.name, &run.latest, &run.finished, &run.lastSuccess, &status, &at, &run.status, &run.uploaded); err != nil {
			return err
		}
		if out[schedule] == nil {
			out[schedule] = &scheduleRuns{}
		}
		if of := out[schedule]; run.latest > latest[schedule] {
			latest[schedule], of.at, of.status = run.latest, at, status
		}
		out[schedule].names = append(out[schedule].names, run)
		return nil
	}, ids)
	return out, err
}

func truthyParts(text, separator string, each func(string) string) (out []string) {
	for part := range strings.SplitSeq(text, separator) {
		if part = each(part); apiwrite.Bool(part) {
			out = append(out, part)
		}
	}
	return out
}

// activeNames is ScheduledDatabaseBackup::activeDatabaseNames().
func (s *backupSchedule) activeNames(kind string, instance bool, sqlite *string, runs []*backupRuns) []string {
	if !s.database {
		return nil
	}
	if instance {
		return []string{"coolify"}
	}
	databases := ""
	if s.databases != nil && phpvalue.Filled(*s.databases) {
		databases = *s.databases
	}
	contains := func(part string) bool { return strings.Contains(kind, part) }
	switch {
	case contains("mongo"):
		return truthyParts(cmp.Or(databases, "*"), "|", func(name string) string {
			if phpvalue.Trim(name) == "*" {
				return "all"
			}
			name, _, _ = strings.Cut(name, ":")
			return phpvalue.Trim(name)
		})
	case s.dumpAll && slices.ContainsFunc([]string{"postgres", "mysql", "mariadb"}, contains):
		return []string{"all"}
	case databases == "" && sqlite != nil && phpvalue.Filled(*sqlite):
		databases = *sqlite
	}
	if databases == "" {
		for _, run := range runs { // The newest comes first.
			if run.name != "" {
				if run.name == "0" {
					return nil
				}
				return []string{run.name}
			}
		}
		return nil
	}
	return truthyParts(databases, ",", phpvalue.Trim)
}

type backupOutcome struct {
	failing, uploadFailing, succeeded bool
	oldestSuccess                     sql.NullTime // Not valid when a database has no successful backup.
}

// outcomeOf is TeamBackups::outcome().
func outcomeOf(runs *scheduleRuns, active []string) backupOutcome {
	var shared []*backupRuns
	named := map[string]*backupRuns{}
	if runs != nil {
		for _, run := range runs.names {
			if slices.Contains(active, run.name) {
				named[run.name] = run
			} else {
				shared = append(shared, run)
			}
		}
	}
	groups := [][]*backupRuns{shared}
	if len(active) > 0 {
		groups = nil
		for _, name := range active {
			group := slices.Clone(shared)
			if run := named[name]; run != nil {
				group = append(group, run)
			}
			groups = append(groups, group)
		}
	}
	var out backupOutcome
	missing := false
	for _, group := range groups {
		last := &backupRuns{}
		var success sql.NullTime
		for _, run := range group {
			if run.finished > last.finished {
				last = run
			}
			success = later(success, run.lastSuccess)
		}
		out.failing = out.failing || last.status == "failed"
		out.uploadFailing = out.uploadFailing || last.uploaded.Valid && !last.uploaded.Bool
		out.succeeded = out.succeeded || success.Valid
		missing = missing || !success.Valid
		if !out.oldestSuccess.Valid || success.Valid && success.Time.Before(out.oldestSuccess.Time) {
			out.oldestSuccess = success
		}
	}
	if missing {
		out.oldestSuccess = sql.NullTime{}
	}
	return out
}

// stale is TeamBackups::isStale().
func (s *backupSchedule) stale(success sql.NullTime, server *backupServer, now time.Time) bool {
	threshold := now.UTC().AddDate(0, 0, -int(s.missingDays))
	if s.missingDays <= 0 {
		timezone := ""
		if server != nil {
			timezone = server.timezone
		}
		cron, err := schedule.Parse(s.frequency)
		if err != nil {
			return false
		}
		// A yearly schedule needs two years, one on February 29 needs up to sixteen.
		const window = 17 * 366 * 24 * time.Hour
		last := cron.Previous(now.In(phptime.Zone(timezone)).Truncate(time.Minute).Add(-time.Minute), window)
		if last.IsZero() {
			return false
		}
		if threshold = cron.Previous(last.Add(-time.Minute), window); threshold.IsZero() {
			return false
		}
	}
	if s.created.Valid && s.created.Time.After(threshold) {
		return false
	}
	return !success.Valid || success.Time.Before(threshold)
}

type backupTarget struct {
	schedules []*backupSchedule
	kind      string // The type of the database.
	instance  bool
	sqlite    *string
}

func (row *backupRow) assess(target backupTarget, runs map[int64]*scheduleRuns, now time.Time) {
	var enabled []*backupSchedule
	var last *scheduleRuns
	allS3, enabledS3 := false, false
	for _, s := range target.schedules {
		allS3 = allS3 || s.s3
		if s.enabled {
			enabled = append(enabled, s)
			enabledS3 = enabledS3 || s.s3
		}
		run := runs[s.id]
		if run == nil {
			continue
		}
		if last == nil || run.at.Valid && (!last.at.Valid || run.at.Time.Unix() > last.at.Time.Unix()) {
			last = run
		}
		for _, name := range run.names {
			row.lastSuccess = later(row.lastSuccess, name.lastSuccess)
		}
	}
	if last != nil {
		row.lastStatus = last.status
	}
	row.schedules, row.enabled, row.s3 = len(target.schedules), len(enabled), allS3
	var failing, stale, succeeded, uploadFailing bool
	for _, s := range enabled {
		var names []*backupRuns
		if runs[s.id] != nil {
			names = runs[s.id].names
		}
		outcome := outcomeOf(runs[s.id], s.activeNames(target.kind, target.instance, target.sqlite, names))
		failing = failing || outcome.failing
		stale = stale || s.stale(outcome.oldestSuccess, row.server, now)
		succeeded = succeeded || outcome.succeeded
		uploadFailing = uploadFailing || s.s3 && outcome.uploadFailing
	}
	if len(enabled) > 0 {
		row.s3 = enabledS3
	}
	switch {
	case len(target.schedules) == 0:
		row.status = backupNotCovered
	case len(enabled) == 0:
		row.status = backupDisabled
	case failing:
		row.status = backupFailing
	case stale:
		row.status = backupStale
	case !succeeded:
		row.status = backupPending
	case uploadFailing:
		row.status = backupUploadFailing
	case !enabledS3:
		row.status = backupLocalOnly
	default:
		row.status = backupHealthy
	}
}

var backupsSupported = []string{"standalone_postgresqls", "standalone_mongodbs", "standalone_mysqls", "standalone_mariadbs", "standalone_clickhouses",
	"standalone_influxdbs", "standalone_sqlites"}

const serviceDatabaseModel = `App\Models\ServiceDatabase`

// teamBackups is TeamBackups::load().
func teamBackups(c *webauth.Context, resources []*teamresources.Resource) ([]*backupRow, error) {
	// PHP reads the resources by type and ID, which decides the order of rows with the same status and name.
	resources = slices.Clone(resources)
	slices.SortStableFunc(resources, func(a, b *teamresources.Resource) int {
		return cmp.Or(slices.Index(teamresources.Tables, a.Table)-slices.Index(teamresources.Tables, b.Table), cmp.Compare(a.ID, b.ID))
	})
	servers := map[int64]*backupServer{}
	if err := webshell.Rows(c, `SELECT s.id,s.uuid,s.name,COALESCE(t.server_timezone,''),COALESCE(s.server_metadata->'transfer'->>'status','')='transferred'
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.deleted_at IS NULL AND s.id=ANY($1)`, func(rows *sql.Rows) error {
		s := &backupServer{}
		err := rows.Scan(&s.id, &s.uuid, &s.name, &s.timezone, &s.transferred)
		servers[s.id] = s
		return err
	}, hosts(resources)); err != nil {
		return nil, err
	}
	serverOf := func(r *teamresources.Resource) *backupServer {
		if r.Host == nil {
			return nil
		}
		return servers[*r.Host]
	}

	sqlite := map[int64]*string{}
	if err := webshell.Rows(c, `SELECT id,sqlite_databases FROM standalone_sqlites WHERE deleted_at IS NULL`, func(rows *sql.Rows) error {
		var id int64
		var databases *string
		err := rows.Scan(&id, &databases)
		sqlite[id] = databases
		return err
	}); err != nil {
		return nil, err
	}
	type member struct {
		id                   int64
		uuid, name, database string
	}
	services, serviceIDs := map[int64][]member{}, []int64{}
	for _, r := range resources {
		if r.Table == "services" {
			serviceIDs = append(serviceIDs, r.ID)
		}
	}
	if err := webshell.Rows(c, `SELECT id,service_id,uuid,name,COALESCE(human_name,''),COALESCE(custom_type,''),COALESCE(image,'') FROM service_databases
 WHERE deleted_at IS NULL AND service_id=ANY($1) ORDER BY id`, func(rows *sql.Rows) error {
		var m member
		var service int64
		var human, custom, image string
		if err := rows.Scan(&m.id, &service, &m.uuid, &m.name, &human, &custom, &image); err != nil {
			return err
		}
		if phpvalue.Filled(human) {
			m.name = human
		}
		if phpvalue.Filled(custom) {
			m.database = "standalone-" + custom
		} else {
			m.database = compose.DatabaseTypeOfImage(image)
			if !slices.ContainsFunc([]string{"mysql", "postgres", "postgis", "mariadb", "mongo", "cassandra"}, func(part string) bool { return strings.Contains(m.database, part) }) {
				return nil
			}
		}
		services[service] = append(services[service], m)
		return nil
	}, serviceIDs); err != nil {
		return nil, err
	}

	// The schedules of databases by the key of the database.
	schedules, scheduleIDs := map[string][]*backupSchedule{}, []int64{}
	databaseKeys, databaseIDs := []string{}, []int64{}
	for _, r := range resources {
		databaseKeys, databaseIDs = append(databaseKeys, r.Key()), append(databaseIDs, r.ID)
		for _, m := range services[r.ID] {
			if r.Table == "services" {
				databaseKeys, databaseIDs = append(databaseKeys, teamresources.Key(serviceDatabaseModel, m.id)), append(databaseIDs, m.id)
			}
		}
	}
	if err := webshell.Rows(c, `SELECT id,database_type,database_id,COALESCE(enabled,false),COALESCE(save_s3,false),COALESCE(dump_all,false),databases_to_backup,frequency,
 COALESCE(missing_backup_notification_days,0),created_at FROM scheduled_database_backups WHERE database_id=ANY($1) AND database_type||'#'||database_id=ANY($2) ORDER BY id`, func(rows *sql.Rows) error {
		s := &backupSchedule{database: true}
		var kind string
		var of int64
		if err := rows.Scan(&s.id, &kind, &of, &s.enabled, &s.s3, &s.dumpAll, &s.databases, &s.frequency, &s.missingDays, &s.created); err != nil {
			return err
		}
		schedules[teamresources.Key(kind, of)] = append(schedules[teamresources.Key(kind, of)], s)
		return nil
	}, databaseIDs, databaseKeys); err != nil {
		return nil, err
	}

	type pending struct {
		row    *backupRow
		target backupTarget
	}
	var databases, storages []pending
	keys, byID := teamresources.ByKey(resources), map[int64]*teamresources.Resource{}
	for _, r := range resources {
		if r.Table == "services" {
			byID[r.ID] = r
		}
		if !slices.Contains(backupsSupported, r.Table) {
			continue
		}
		kind := "standalone-" + strings.ToLower(strings.TrimPrefix(teamresources.Models[r.Table], "Standalone"))
		target := backupTarget{schedules: schedules[r.Key()], kind: kind, instance: r.Table == "standalone_postgresqls" && r.ID == 0}
		if r.Table == "standalone_sqlites" {
			target.sqlite = sqlite[r.ID]
		}
		databases = append(databases, pending{&backupRow{key: "database-" + strings.Replace(r.Key(), "#", "-", 1), name: r.Name, typeLabel: engineName(kind),
			resource: r, logo: true, server: serverOf(r), url: c.Path("project.database.backup.index", r.Params()...)}, target})
	}
	for _, r := range resources {
		if r.Table != "services" {
			continue
		}
		for _, m := range services[r.ID] {
			databases = append(databases, pending{&backupRow{key: "service-database-" + serviceDatabaseModel + "-" + strconv.FormatInt(m.id, 10), name: m.name,
				typeLabel: engineName(m.database) + " in " + r.Name, resource: r, server: serverOf(r),
				url: c.Path("project.service.database.backups", append(r.Params(), "stack_service_uuid", m.uuid)...)},
				backupTarget{schedules: schedules[teamresources.Key(serviceDatabaseModel, m.id)], kind: m.database}})
		}
	}
	if err := webshell.Rows(c, `SELECT b.id,b.enabled,b.save_s3,b.frequency,COALESCE(b.missing_backup_notification_days,0),b.created_at,
 CASE WHEN f.id IS NULL THEN 'Volume' ELSE 'Directory' END,COALESCE(f.fs_path,v.name),COALESCE(f.resource_type,v.resource_type),
 COALESCE(f.resource_id,v.resource_id),COALESCE(a.service_id,d.service_id,0) FROM scheduled_volume_backups b
 LEFT JOIN local_file_volumes f ON b.backupable_type='App\Models\LocalFileVolume' AND f.id=b.backupable_id
 LEFT JOIN local_persistent_volumes v ON b.backupable_type='App\Models\LocalPersistentVolume' AND v.id=b.backupable_id
 LEFT JOIN service_applications a ON COALESCE(f.resource_type,v.resource_type)='App\Models\ServiceApplication' AND a.id=COALESCE(f.resource_id,v.resource_id) AND a.deleted_at IS NULL
 LEFT JOIN service_databases d ON COALESCE(f.resource_type,v.resource_type)='App\Models\ServiceDatabase' AND d.id=COALESCE(f.resource_id,v.resource_id) AND d.deleted_at IS NULL
 WHERE b.team_id=$1 AND (f.id IS NOT NULL OR v.id IS NOT NULL) ORDER BY b.id`, func(rows *sql.Rows) error {
		s := &backupSchedule{}
		var kind string
		var name, model *string
		var of *int64
		var service int64
		if err := rows.Scan(&s.id, &s.enabled, &s.s3, &s.frequency, &s.missingDays, &s.created, &kind, &name, &model, &of, &service); err != nil {
			return err
		}
		if model == nil || of == nil {
			return nil
		}
		owner := keys[teamresources.Key(*model, *of)]
		if service != 0 {
			owner = byID[service]
		}
		if owner == nil {
			return nil
		}
		page := "backup.index"
		switch {
		case owner.Table == "services":
			page = "volume-backups.index"
		case owner.Table != "applications":
			page = "persistent-storage"
		}
		storages = append(storages, pending{&backupRow{key: "volume-" + strconv.FormatInt(s.id, 10), name: phpvalue.OrEmpty(name), typeLabel: kind + " of " + owner.Name,
			resource: owner, logo: true, server: serverOf(owner), url: c.Path(owner.Page(page), owner.Params()...)}, backupTarget{schedules: []*backupSchedule{s}}})
		return nil
	}, c.Team.ID); err != nil {
		return nil, err
	}

	out, now := []*backupRow{}, c.App.Now()
	for _, group := range []struct {
		items          []pending
		table, foreign sqltext.SQL
		name           sqltext.SQL
	}{{databases, "scheduled_database_backup_executions", "scheduled_database_backup_id", "database_name"},
		{storages, "scheduled_volume_backup_executions", "scheduled_volume_backup_id", ""}} {
		scheduleIDs = scheduleIDs[:0]
		for _, item := range group.items {
			for _, s := range item.target.schedules {
				scheduleIDs = append(scheduleIDs, s.id)
			}
		}
		runs, err := runsOf(c, group.table, group.foreign, group.name, scheduleIDs)
		if err != nil {
			return nil, err
		}
		for _, item := range group.items {
			if item.row.server != nil && item.row.server.transferred {
				continue
			}
			item.row.assess(item.target, runs, now)
			out = append(out, item.row)
		}
	}
	slices.SortStableFunc(out, func(a, b *backupRow) int {
		return cmp.Or(cmp.Compare(a.status, b.status), phpvalue.CompareNatural(a.name, b.name))
	})
	return out, nil
}

func hosts(resources []*teamresources.Resource) []int64 {
	out := map[int64]bool{}
	for _, r := range resources {
		if r.Host != nil {
			out[*r.Host] = true
		}
	}
	return slices.AppendSeq([]int64{}, maps.Keys(out))
}

// queryList reads a list from the query: only text values, each once.
func queryList(c *webauth.Context, name string) []string {
	var values []any
	switch v := c.Input[name].(type) {
	case []any:
		values = v
	case map[string]any:
		// PHP keeps the order of the query, which this map does not have. Clients send the keys in ascending order.
		for _, key := range slices.SortedFunc(maps.Keys(v), phpvalue.CompareNatural) {
			values = append(values, v[key])
		}
	}
	out := []string{}
	for _, value := range values {
		if text, ok := value.(string); ok && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

func keep(values []string, known func(string) bool) []string {
	return slices.DeleteFunc(values, func(value string) bool { return !known(value) })
}

// pageOf is the page of a list and its numbers.
type pageOf struct{ page, perPage, last, from, to, total int }

func paginate(c *webauth.Context, total int) pageOf {
	p := pageOf{perPage: 25, page: 1, total: total}
	if n := int(apiwrite.Int(c.Input.String("perPage"))); n != 0 {
		p.perPage = max(1, min(100, n))
	}
	p.last = max(1, (total+p.perPage-1)/p.perPage)
	if text := c.Input.String("page"); text != "" {
		p.page = int(max(1, min(apiwrite.Int(text), int64(p.last))))
	}
	p.from, p.to = min((p.page-1)*p.perPage, total), min(p.page*p.perPage, total)
	return p
}

func (p pageOf) props() inertia.Props {
	from := 0
	if p.to > p.from {
		from = p.from + 1
	}
	to := p.to
	if from == 0 {
		to = 0
	}
	return inertia.P("from", from, "to", to, "total", p.total, "currentPage", p.page, "lastPage", p.last)
}

// namedOptions are the options of a filter, sorted by their label like PHP with SORT_NATURAL | SORT_FLAG_CASE.
func namedOptions(names map[string]string, order []string) []inertia.Props {
	slices.SortStableFunc(order, func(a, b string) int { return phpvalue.CompareNatural(names[a], names[b]) })
	out := []inertia.Props{}
	for _, uuid := range order {
		out = append(out, option(uuid, names[uuid]))
	}
	return out
}

func backupsState(c *webauth.Context, checks *dashboardChecks) (inertia.Props, error) {
	rows, err := checks.backups()
	if err != nil {
		return nil, err
	}
	servers, projects := map[string]string{}, map[string]string{}
	var serverOrder, projectOrder []string
	for _, row := range rows {
		if s := row.server; s != nil && servers[s.uuid] == "" {
			servers[s.uuid], serverOrder = s.name, append(serverOrder, s.uuid)
		}
		if r := row.resource; projects[r.Project] == "" {
			projects[r.Project], projectOrder = r.ProjectName, append(projectOrder, r.Project)
		}
	}
	search := c.Input.String("search")
	chosenServers := keep(queryList(c, "servers"), func(uuid string) bool { return slices.Contains(serverOrder, uuid) })
	chosenProjects := keep(queryList(c, "projects"), func(uuid string) bool { return slices.Contains(projectOrder, uuid) })
	chosen := keep(queryList(c, "statuses"), func(value string) bool {
		return slices.ContainsFunc(coverages, func(status struct{ value, label, badge, attention string }) bool { return status.value == value })
	})
	needle, counts := strings.ToLower(phpvalue.Trim(search)), make([]int, len(coverages))
	var shown []*backupRow
	for _, row := range rows {
		server, uuid := "", ""
		if row.server != nil {
			server, uuid = row.server.name, row.server.uuid
		}
		if len(chosenServers) > 0 && !slices.Contains(chosenServers, uuid) || len(chosenProjects) > 0 && !slices.Contains(chosenProjects, row.resource.Project) ||
			!strings.Contains(strings.ToLower(row.name+" "+row.typeLabel+" "+row.resource.ProjectName+" "+server), needle) {
			continue
		}
		counts[row.status]++
		if len(chosen) == 0 || slices.Contains(chosen, coverages[row.status].value) {
			shown = append(shown, row)
		}
	}
	var options []inertia.Props
	for i, status := range coverages {
		options = append(options, option(status.value, status.label).With("badgeType", status.badge).With("count", counts[i]))
	}
	page := paginate(c, len(shown))
	shown = shown[page.from:page.to]
	var resources []*teamresources.Resource
	for _, row := range shown {
		resources = append(resources, row.resource)
	}
	images, err := teamresources.Logos(c, resources)
	if err != nil {
		return nil, err
	}
	data, now := []inertia.Props{}, c.App.Now()
	for _, row := range shown {
		var logo, server, success any
		icon := "database"
		if row.logo {
			logo, icon = images[row.resource.Key()], row.resource.Icon()
		}
		if row.server != nil {
			server = row.server.name
		}
		if row.lastSuccess.Valid {
			success = inertia.P("human", phptime.Ago(row.lastSuccess.Time, now), "title", dayDateTime(row.lastSuccess))
		}
		destination := "Local"
		if row.schedules == 0 {
			destination = "-"
		} else if row.s3 {
			destination = "S3"
		}
		status := coverages[row.status]
		data = append(data, inertia.P("key", row.key, "name", row.name, "logo", logo, "icon", icon, "url", row.url,
			"place", row.typeLabel+" · "+row.resource.Context(), "server", server, "statusLabel", status.label, "badgeType", status.badge,
			"notCovered", row.status == backupNotCovered, "running", phpvalue.OrEmpty(row.lastStatus) == "running", "lastSuccess", success,
			"schedules", row.schedules, "enabledSchedules", row.enabled, "destination", destination))
	}
	return inertia.P("state", inertia.P("search", search, "servers", chosenServers, "projects", chosenProjects, "statuses", chosen, "page", page.page, "perPage", page.perPage),
		"statusOptions", options, "serverOptions", namedOptions(servers, serverOrder), "projectOptions", namedOptions(projects, projectOrder),
		"hasFilters", len(chosenServers) > 0 || len(chosenProjects) > 0 || len(chosen) > 0 || phpvalue.Filled(search), "hasResources", len(rows) > 0,
		"pagination", page.props(), "rows", data), nil
}

func Backups(c *webauth.Context) (*webauth.Response, error) {
	checks := newChecks(c)
	state, err := backupsState(c, checks)
	if err != nil {
		return nil, err
	}
	tabs, err := checks.tabs()
	if err != nil {
		return nil, err
	}
	return c.Render("Fleet/Backups", inertia.P("title", "Backups | Coolify", "dashboardTabs", tabs, "listing", state,
		"urls", inertia.P("data", c.Path("backups.data"))))
}

func BackupsData(c *webauth.Context) (*webauth.Response, error) {
	state, err := backupsState(c, newChecks(c))
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}
