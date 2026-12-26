package backups

import (
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/backupstorage"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webdownload"
	"app/internal/webresource"
)

func ListVolumeExecutions(p *webresource.Page) (*webauth.Response, error) {
	v, err := findVolume(p, p.Params["backup_uuid"])
	if err != nil {
		return nil, err
	}
	page, err := v.executionPage(queryNumber(p, "page", 1), queryNumber(p, "perPage", 10))
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, page)
}

// queryNumber is $request->integer().
func queryNumber(p *webresource.Page, name string, missing int64) int64 {
	if !p.R.URL.Query().Has(name) {
		return missing
	}
	return apiwrite.Int(p.Query(name))
}

// paged are the props of a paginator. count is the number of rows on the page.
func paged(total, page, size, count int64) inertia.Props {
	from, to := int64(0), int64(0)
	if count > 0 {
		from = (page-1)*size + 1
		to = from + count - 1
	}
	return inertia.P("total", total, "page", page, "lastPage", max(1, (total+size-1)/size), "perPage", size, "from", from, "to", to)
}

// volumeRun is an execution of a volume schedule.
type volumeRun struct {
	id                                          int64
	status, file, recovery                      string
	fileName, message                           sql.NullString
	size                                        sql.NullInt64
	created, updated                            time.Time
	finished                                    sql.NullTime
	uploaded, gone, localGone, stop, s3, urgent sql.NullBool
	copies                                      []volumeCopy
}

type volumeCopy struct {
	id             int64
	name           sql.NullString
	uploaded, gone sql.NullBool
	message        sql.NullString
}

func (v *volumeCall) executionPage(page, size int64) (inertia.Props, error) {
	page, size = max(1, page), max(1, min(100, size))
	var total int64
	if err := v.Unit.Tx.QueryRowContext(v.Context, "SELECT count(*) FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=$1", v.Volume.ID()).Scan(&total); err != nil {
		return nil, err
	}
	runs, err := v.runs(size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	zone, _, err := serverTimezone(v.Page)
	if err != nil {
		return nil, err
	}
	readable, err := v.Can("viewSensitive")
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, run := range runs {
		rows = append(rows, run.props(v.App.Now(), zone, readable))
	}
	return append(paged(total, page, size, int64(len(rows))), inertia.P("executions", rows)...), nil
}

func (v *volumeCall) runs(limit, offset int64) (list []*volumeRun, err error) {
	rows, err := v.Unit.Tx.QueryContext(v.Context, `SELECT id,coalesce(status,''),filename,coalesce(recovery_error,''),message,size,created_at,updated_at,finished_at,s3_uploaded,s3_storage_deleted,
 local_storage_deleted,stop_recovery_pending,s3_cleanup_pending,recovery_needs_attention FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=$1 ORDER BY created_at DESC,id LIMIT $2 OFFSET $3`,
		v.Volume.ID(), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found, keys := map[int64]*volumeRun{}, []int64{}
	for rows.Next() {
		r := &volumeRun{}
		if err := rows.Scan(&r.id, &r.status, &r.fileName, &r.recovery, &r.message, &r.size, &r.created, &r.updated, &r.finished, &r.uploaded, &r.gone, &r.localGone, &r.stop, &r.s3, &r.urgent); err != nil {
			return nil, err
		}
		list, found[r.id], keys = append(list, r), r, append(keys, r.id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	copies, err := v.Unit.Tx.QueryContext(v.Context, `SELECT r.execution_id,r.id,s.name,r.s3_uploaded,r.s3_storage_deleted,r.message FROM volume_backup_s3_replicas r LEFT JOIN s3_storages s ON s.id=r.s3_storage_id
 WHERE r.execution_id=ANY($1) ORDER BY r.id`, keys)
	if err != nil {
		return nil, err
	}
	defer copies.Close()
	for copies.Next() {
		var run int64
		var c volumeCopy
		if err := copies.Scan(&run, &c.id, &c.name, &c.uploaded, &c.gone, &c.message); err != nil {
			return nil, err
		}
		found[run].copies = append(found[run].copies, c)
	}
	return list, copies.Err()
}

func isTrue(b sql.NullBool) bool  { return b.Valid && b.Bool }
func isFalse(b sql.NullBool) bool { return b.Valid && !b.Bool }

var recoveryErrors = map[string]string{"s3_auth": "S3 credentials", "s3_bucket": "S3 bucket missing", "server_unreachable": "server unreachable", "remote_command": "remote command failed"}

func (c *volumeCopy) props(running, readable bool) inertia.Props {
	name := "Removed S3 storage"
	if c.name.Valid {
		name = c.name.String
	}
	status, kind, title := any(nil), "success", any(nil)
	switch {
	case c.gone.Bool:
		status, kind = "deleted", "neutral"
	case !c.uploaded.Valid && running:
		status, kind = "pending", "neutral"
	case !c.uploaded.Valid:
		status, kind = "not uploaded", "neutral"
	case !c.uploaded.Bool:
		status, kind = "failed", "error"
	}
	if readable && c.message.Valid {
		title = c.message.String
	}
	return inertia.P("id", c.id, "label", name, "status", status, "type", kind, "title", title)
}

// props is VolumeBackupRows::executionRow().
func (r *volumeRun) props(now time.Time, zone string, readable bool) inertia.Props {
	running, finished := r.status == "running", r.updated
	if r.finished.Valid {
		finished = r.finished.Time
	}
	label, kind := apiwrite.Headline(r.status), executionKinds[r.status]
	switch {
	case running:
		label = "In progress"
	case r.status == "success" && isFalse(r.uploaded):
		label, kind = "S3 warning", "warning"
	case kind == "":
		kind = "neutral"
	}
	copies, remains, downloadable := []inertia.Props{}, false, !r.localGone.Bool
	for _, c := range r.copies {
		copies = append(copies, c.props(running, readable))
		remains = remains || isTrue(c.uploaded) && !c.gone.Bool
	}
	downloadable = downloadable || remains
	var legacy any
	if len(copies) == 0 {
		remains = isTrue(r.uploaded) && !r.gone.Bool
		if r.uploaded.Valid {
			status, kind := "S3 failed", "error"
			if r.gone.Bool {
				status, kind = "S3 deleted", "neutral"
			} else if r.uploaded.Bool {
				status, kind = "S3", "success"
			}
			legacy = inertia.P("status", status, "type", kind)
		}
	}
	started, ended := phptime.InServerZone(r.created, zone), phptime.InServerZone(finished, zone)
	title := "Started: " + started
	var runningFor, finishedAt, finishedAgo, duration, file, message, recoveryTitle any
	if running {
		runningFor = phptime.Duration(r.created, now)
	} else {
		title += "\nEnded: " + ended
		finishedAt, finishedAgo, duration = ended, phptime.Ago(finished, now), phptime.Duration(r.created, finished)
	}
	if r.fileName.Valid {
		file = r.fileName.String
	}
	if readable && apiwrite.Bool(r.message.String) {
		message = r.message.String
	}
	size := "-"
	if r.size.Int64 > 0 {
		size = resourcepage.FormatBytes(r.size.Int64)
	}
	recovery := recoveryErrors[r.recovery]
	if recovery == "" {
		recovery = "unknown error"
	}
	if apiwrite.Bool(r.recovery) {
		recoveryTitle = "Last attempt: " + recovery
	}
	actions, boxes := []string{"This backup will be permanently deleted from local storage."}, []inertia.Props{}
	if r.localGone.Bool {
		actions[0] = "This backup execution record will be deleted."
	}
	if remains {
		boxes = append(boxes, inertia.P("id", "delete_backup_s3", "label", "Delete the selected backup permanently from every S3 storage"))
	}
	return inertia.P("id", r.id, "status", r.status, "statusLabel", label, "statusType", kind, "filename", file, "title", title, "runningFor", runningFor, "finishedAt", finishedAt,
		"finishedAgo", finishedAgo, "duration", duration, "size", size, "localDeleted", r.localGone.Bool, "replicas", copies, "legacyS3", legacy,
		"recoveryPending", !running && (r.stop.Bool || r.s3.Bool), "recoveryNeedsAttention", r.urgent.Bool, "recoveryErrorLabel", recovery, "recoveryTitle", recoveryTitle,
		"downloadable", r.status == "success" && downloadable, "deleteActions", actions, "deleteCheckboxes", boxes, "message", message)
}

// resourceRuns are the executions of all schedules of a service or an application: its databases, then its volumes. $1 is the class of
// the resource and $2 its ID.
const resourceRuns = `SELECT 'database' kind,e.id,e.uuid,CASE WHEN coalesce(d.human_name,'') IN ('','0') THEN d.name ELSE d.human_name END target,'Database' type,b.frequency,e.status,e.created_at,e.updated_at,e.finished_at,
 CAST(NULLIF(e.size,'') AS BIGINT) size,e.message,e.filename,e.local_storage_deleted
 FROM scheduled_database_backup_executions e JOIN scheduled_database_backups b ON b.id=e.scheduled_database_backup_id JOIN service_databases d ON d.id=b.database_id
 WHERE b.database_type='App\Models\ServiceDatabase' AND d.deleted_at IS NULL AND CASE WHEN $1::text='App\Models\Service' THEN d.service_id ELSE d.application_id END=$2
 UNION ALL SELECT 'storage',e.id,e.uuid,coalesce(f.fs_path,v.name),CASE WHEN f.id IS NULL THEN 'Volume' ELSE 'Directory' END,b.frequency,e.status,e.created_at,e.updated_at,e.finished_at,
 e.size,e.message,e.filename,e.local_storage_deleted
 FROM scheduled_volume_backup_executions e JOIN scheduled_volume_backups b ON b.id=e.scheduled_volume_backup_id
 LEFT JOIN local_file_volumes f ON f.id=b.backupable_id AND b.backupable_type='App\Models\LocalFileVolume' LEFT JOIN local_persistent_volumes v ON v.id=b.backupable_id AND b.backupable_type='App\Models\LocalPersistentVolume'
 WHERE b.id IN (SELECT id FROM scheduled_volume_backups WHERE ` + backupschedules.OfResource + `)`

var resourceOrders = map[string]string{"target": "lower(target)", "type": "type", "schedule": "frequency", "status": "status", "started": "created_at", "size": "size"}

type resourceRun struct {
	kind, uuid, target, label, frequency, status string
	id                                           int64
	created, updated                             time.Time
	finished                                     sql.NullTime
	size                                         sql.NullInt64
	message, file                                sql.NullString
	gone                                         sql.NullBool
	storages                                     []string
	copies                                       bool
}

func findRuns(p *webresource.Page, uuid, order string, limit, offset int64) (list []*resourceRun, err error) {
	rows, err := p.Unit.Tx.QueryContext(p, "SELECT kind,id,uuid,target,type,frequency,coalesce(status,''),created_at,updated_at,finished_at,size,message,filename,local_storage_deleted FROM ("+resourceRuns+
		") runs WHERE $3='' OR uuid=$3 ORDER BY "+order+",created_at DESC,id DESC,kind LIMIT $4 OFFSET $5", p.Record.Model.Class, p.Record.ID(), uuid, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r := &resourceRun{}
		if err := rows.Scan(&r.kind, &r.id, &r.uuid, &r.target, &r.label, &r.frequency, &r.status, &r.created, &r.updated, &r.finished, &r.size, &r.message, &r.file, &r.gone); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func ListResourceExecutions(p *webresource.Page) (*webauth.Response, error) {
	sort := "started_desc"
	if p.R.URL.Query().Has("sort") {
		sort = p.Query("sort")
	}
	page, err := resourceExecutions(p, queryNumber(p, "page", 1), queryNumber(p, "perPage", 10), sort)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, page)
}

// resourceExecutions is ServiceBackupExecutions::page().
func resourceExecutions(p *webresource.Page, page, size int64, sort string) (inertia.Props, error) {
	size = max(1, min(100, size))
	column, direction, _ := strings.Cut(sort, "_")
	if resourceOrders[column] == "" || direction != "asc" && direction != "desc" {
		sort, column, direction = "started_desc", "started", "desc"
	}
	var total int64
	if err := p.Unit.Tx.QueryRowContext(p, "SELECT count(*) FROM ("+resourceRuns+") runs", p.Record.Model.Class, p.Record.ID()).Scan(&total); err != nil {
		return nil, err
	}
	page = min(max(1, page), max(1, (total+size-1)/size))
	runs, err := findRuns(p, "", resourceOrders[column]+" "+direction, size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	for _, kind := range []string{"database", "storage"} {
		if err := loadCopies(p, runs, kind); err != nil {
			return nil, err
		}
	}
	zone, _, err := serverTimezone(p)
	if err != nil {
		return nil, err
	}
	readable, err := p.Can("viewSensitive")
	if err != nil {
		return nil, err
	}
	var secrets redaction.Secrets
	if readable && slices.ContainsFunc(runs, func(r *resourceRun) bool { return r.kind == "database" }) {
		resource, err := redaction.Load(p, p.Unit.Tx, p.Record.Model.Class, p.Record.ID())
		if err != nil {
			return nil, err
		}
		if secrets, err = resource.LogSecretsWith(redaction.LogOptions{SkipRemote: true}); err != nil {
			return nil, err
		}
	}
	rows := []inertia.Props{}
	for _, run := range runs {
		rows = append(rows, run.props(p, zone, readable, secrets))
	}
	storage, err := webdownload.Storage(p.Context)
	return append(paged(total, page, size, int64(len(rows))), inertia.P("sort", sort, "s3Downloads", storage != 0, "executions", rows)...), err
}

// loadCopies reads the storages of the executions of one kind.
func loadCopies(p *webresource.Page, runs []*resourceRun, kind string) error {
	table := backupstorage.Database.Replicas
	if kind == "storage" {
		table = backupstorage.Volume.Replicas
	}
	found, keys := map[int64]*resourceRun{}, []int64{}
	for _, run := range runs {
		if run.kind == kind {
			found[run.id], keys = run, append(keys, run.id)
		}
	}
	rows, err := p.Unit.Tx.QueryContext(p, `SELECT r.execution_id,coalesce(s.name,''),coalesce(s.type,''),coalesce(s.bucket,''),coalesce(s.team_id=$2,false),coalesce(`+backupstorage.LiveCopy+`,false)
 FROM `+table+` r LEFT JOIN s3_storages s ON s.id=r.s3_storage_id WHERE r.execution_id=ANY($1) ORDER BY r.id`, keys, p.TeamID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key int64
		var name, storage, bucket string
		var own, live bool
		if err := rows.Scan(&key, &name, &storage, &bucket, &own, &live); err != nil {
			return err
		}
		label := "Unavailable"
		if own {
			label = storageLabel(name, storage, bucket)
		}
		run := found[key]
		run.storages, run.copies = append(run.storages, label), run.copies || live
	}
	return rows.Err()
}

func (r *resourceRun) download(p *webresource.Page) string {
	route := "download.backup"
	if r.kind == "storage" {
		route = "download.volume-backup"
	}
	return p.RouteURL(route, "executionId", strconv.FormatInt(r.id, 10))
}

func (r *resourceRun) props(p *webresource.Page, zone string, readable bool, secrets redaction.Secrets) inertia.Props {
	now, running, finished := p.App.Now(), r.status == "running", r.updated
	if r.finished.Valid {
		finished = r.finished.Time
	}
	kind := executionKinds[r.status]
	if kind == "" {
		kind = "neutral"
	}
	started, ended := phptime.InServerZone(r.created, zone), phptime.InServerZone(finished, zone)
	title := "Started: " + started
	var tooltip, runningFor, message, file, link any
	if running {
		runningFor = phptime.Duration(r.created, now)
	} else {
		title += "\nEnded: " + ended
	}
	if len(r.storages) > 0 {
		tooltip = "S3 storage: " + strings.Join(r.storages, ", ")
	}
	if readable && r.message.Valid {
		message = r.message.String
		if r.kind == "database" {
			message = secrets.Redact(r.message.String)
		}
	}
	if r.file.Valid {
		file = r.file.String
	}
	if r.status == "success" && (!r.gone.Bool || r.copies) {
		link = r.download(p)
	}
	size := "-"
	if r.size.Int64 != 0 {
		size = resourcepage.FormatBytes(r.size.Int64)
	}
	return inertia.P("id", r.kind+":"+strconv.FormatInt(r.id, 10), "uuid", r.uuid, "target", r.target, "type", r.label, "schedule", r.frequency, "s3Tooltip", tooltip, "status", r.status,
		"statusLabel", apiwrite.Headline(r.status), "statusType", kind, "title", title, "started", started, "startedAgo", phptime.Ago(r.created, now), "runningFor", runningFor, "finishedAt", ended,
		"finishedAgo", phptime.Ago(finished, now), "duration", phptime.Duration(r.created, finished), "size", size, "filename", file, "message", message, "downloadUrl", link)
}

func DownloadResourceExecution(c *webauth.Context) (*webauth.Response, error) {
	var run *resourceRun
	var server *remote.Server
	var link string
	response, err := OnResource("manageBackups", func(p *webresource.Page) (*webauth.Response, error) {
		if errs := p.Form().Validate(nil, apiwrite.F("uuid", "required|string")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		runs, err := findRuns(p, p.Form().Text("uuid"), "created_at DESC", 1, 0)
		if err != nil {
			return nil, err
		}
		if len(runs) == 0 {
			return nil, webauth.NotFound
		}
		run, link = runs[0], runs[0].download(p)
		if !run.gone.Bool {
			server, err = resourcepage.ServerOfPage(p)
		}
		return nil, err
	})(c)
	if response != nil || err != nil {
		return response, err
	}
	return answerDownload(c, server, run.file.String, link)
}
