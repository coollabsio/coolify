package servertransfer

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
)

// onServer is the condition for a table r with a destination on server $1.
const onServer = `(r.destination_type='App\Models\StandaloneDocker' AND r.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR r.destination_type='App\Models\SwarmDocker' AND r.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1))`

// placed selects the ids of the records of a kind that match the condition on r.
func placed(kind, condition string) string {
	model := apiwrite.ModelOf(kind)
	if model.SoftDeletes {
		condition += " AND r.deleted_at IS NULL"
	}
	return fmt.Sprintf("SELECT r.id FROM %s r WHERE %s", model.Table, condition)
}

// morphIn matches a morph relation with the records of a kind.
func morphIn(relation, kind, ids string) string {
	return fmt.Sprintf("%[1]s_type='%[2]s' AND %[1]s_id IN (%[3]s)", relation, apiwrite.ModelOf(kind).Class, ids)
}

// runningJobs counts the backups and scheduled tasks that run on the server. A
// run that has been running for a day is left over from a stopped worker.
func runningJobs(u *apiwrite.Unit, server int64) ([]job, error) {
	applications, services := placed("application", onServer), placed("service", onServer)
	ofService := "r.service_id IN (" + placed("service", "r.server_id=$1") + ")"

	databases := []string{morphIn("s.database", "service_database",
		placed("service_database", "CASE WHEN COALESCE(r.application_id,0)<>0 THEN r.application_id IN ("+applications+") ELSE r.service_id IN ("+services+") END"))}
	storages := []string{
		morphIn("v.resource", "service_application", placed("service_application", ofService)),
		morphIn("v.resource", "service_database", placed("service_database", ofService)),
	}
	for _, kind := range slices.Concat([]string{"application", "service"}, apiwrite.Databases) {
		if kind != "application" && kind != "service" {
			databases = append(databases, morphIn("s.database", kind, placed(kind, onServer)))
		}
		storages = append(storages, morphIn("v.resource", kind, placed(kind, onServer)))
	}
	volumes := []string{}
	for _, kind := range []string{"local_persistent_volume", "local_file_volume"} {
		volumes = append(volumes, morphIn("s.backupable", kind, "SELECT v.id FROM "+apiwrite.ModelOf(kind).Table+" v WHERE "+strings.Join(storages, " OR ")))
	}
	tasks := "CASE WHEN EXISTS(SELECT 1 FROM applications a WHERE a.id=s.application_id AND a.deleted_at IS NULL) THEN s.application_id IN (" + applications + ") ELSE s.service_id IN (" + services + ") END"

	jobs := []job{}
	for _, kind := range []struct{ label, schedule, condition string }{
		{"database backup", "scheduled_database_backup", strings.Join(databases, " OR ")},
		{"volume backup", "scheduled_volume_backup", strings.Join(volumes, " OR ")},
		{"scheduled task", "scheduled_task", tasks},
	} {
		count := 0
		if err := u.Tx.QueryRowContext(u.Ctx, fmt.Sprintf("SELECT COUNT(*) FROM %[1]s_executions e JOIN %[1]ss s ON s.id=e.%[1]s_id WHERE e.status='running' AND e.created_at>$2 AND (%[2]s)", kind.schedule, kind.condition),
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
