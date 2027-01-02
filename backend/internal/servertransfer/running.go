package servertransfer

import (
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

// onServer is the condition for a table r with a destination on server $1.
const onServer = `(r.destination_type='App\Models\StandaloneDocker' AND r.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR r.destination_type='App\Models\SwarmDocker' AND r.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1))`

// placed selects the ids of the records of a kind that match the condition on r.
func placed(kind string, condition sqltext.SQL) sqltext.SQL {
	model := apiwrite.ModelOf(kind)
	if model.SoftDeletes {
		condition += " AND r.deleted_at IS NULL"
	}
	return "SELECT r.id FROM " + sqltext.Name(model.Table) + " r WHERE " + condition
}

// morphIn matches a morph relation with the records of a kind.
func morphIn(relation sqltext.SQL, kind string, ids sqltext.SQL) sqltext.SQL {
	return relation + "_type=" + sqltext.Quote(apiwrite.ModelOf(kind).Class) + " AND " + relation + "_id IN (" + ids + ")"
}

// runningJobs counts the backups and scheduled tasks that run on the server. A
// run that has been running for a day is left over from a stopped worker.
func runningJobs(u *apiwrite.Unit, server int64) ([]job, error) {
	applications, services := placed("application", onServer), placed("service", onServer)
	ofService := "r.service_id IN (" + placed("service", "r.server_id=$1") + ")"

	databases := []sqltext.SQL{morphIn("s.database", "service_database",
		placed("service_database", "CASE WHEN COALESCE(r.application_id,0)<>0 THEN r.application_id IN ("+applications+") ELSE r.service_id IN ("+services+") END"))}
	storages := []sqltext.SQL{
		morphIn("v.resource", "service_application", placed("service_application", ofService)),
		morphIn("v.resource", "service_database", placed("service_database", ofService)),
	}
	for _, kind := range slices.Concat([]string{"application", "service"}, apiwrite.Databases) {
		if kind != "application" && kind != "service" {
			databases = append(databases, morphIn("s.database", kind, placed(kind, onServer)))
		}
		storages = append(storages, morphIn("v.resource", kind, placed(kind, onServer)))
	}
	volumes := []sqltext.SQL{}
	for _, kind := range []string{"local_persistent_volume", "local_file_volume"} {
		volumes = append(volumes, morphIn("s.backupable", kind, "SELECT v.id FROM "+sqltext.Name(apiwrite.ModelOf(kind).Table)+" v WHERE "+sqltext.Join(storages, " OR ")))
	}
	tasks := "CASE WHEN EXISTS(SELECT 1 FROM applications a WHERE a.id=s.application_id AND a.deleted_at IS NULL) THEN s.application_id IN (" + applications + ") ELSE s.service_id IN (" + services + ") END"

	jobs := []job{}
	for _, kind := range []struct {
		label               string
		schedule, condition sqltext.SQL
	}{
		{"database backup", "scheduled_database_backup", sqltext.Join(databases, " OR ")},
		{"volume backup", "scheduled_volume_backup", sqltext.Join(volumes, " OR ")},
		{"scheduled task", "scheduled_task", tasks},
	} {
		count := 0
		if err := u.Tx.QueryRowContext(u.Ctx, "SELECT COUNT(*) FROM "+kind.schedule+"_executions e JOIN "+kind.schedule+"s s ON s.id=e."+kind.schedule+"_id WHERE e.status='running' AND e.created_at>$2 AND ("+kind.condition+")",
			server, u.Now().Add(-24*time.Hour).Format(time.DateTime)).Scan(&count); err != nil {
			return nil, err
		}
		jobs = append(jobs, job{kind.label, count})
	}
	return jobs, nil
}

type job struct {
	label string
	count int
}
