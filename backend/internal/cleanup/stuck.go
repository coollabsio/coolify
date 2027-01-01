package cleanup

import (
	"context"
	"errors"
	"log"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/jobs/misc"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/teamrecords"
	"app/models"

	// The model events of the parts of a service.
	_ "app/internal/composestore"
)

// databases are the standalone databases in the order of the command.
var databases = []struct{ model, table string }{
	{"StandalonePostgresql", "standalone_postgresqls"}, {"StandaloneRedis", "standalone_redis"}, {"StandaloneKeydb", "standalone_keydbs"},
	{"StandaloneDragonfly", "standalone_dragonflies"}, {"StandaloneClickhouse", "standalone_clickhouses"}, {"StandaloneInfluxdb", "standalone_influxdbs"},
	{"StandaloneMongodb", "standalone_mongodbs"}, {"StandaloneMysql", "standalone_mysqls"}, {"StandaloneMariadb", "standalone_mariadbs"},
	{"StandaloneSqlite", "standalone_sqlites"},
}

var (
	noService = `NOT EXISTS (SELECT 1 FROM services s WHERE s.id = r.service_id AND s.deleted_at IS NULL)`
	unplaced  = `r.deleted_at IS NULL AND (NOT EXISTS (SELECT 1 FROM environments e WHERE e.id = r.environment_id) OR NOT ` + serverOf("r") + `)`
)

// serverOf tells if the destination of a resource has a server.
func serverOf(alias string) string {
	return `EXISTS (SELECT 1 FROM servers v WHERE v.deleted_at IS NULL AND v.id = CASE ` + alias + `.destination_type
 WHEN 'App\Models\StandaloneDocker' THEN (SELECT t.server_id FROM standalone_dockers t WHERE t.id = ` + alias + `.destination_id)
 WHEN 'App\Models\SwarmDocker' THEN (SELECT t.server_id FROM swarm_dockers t WHERE t.id = ` + alias + `.destination_id) END)`
}

// StuckResources is cleanup:stucked-resources. It deletes what a stopped or failed deletion left behind. An error ends
// only its own step.
func StuckResources(ctx context.Context, d *live.Deps) error {
	type step struct {
		name string
		run  func(ctx context.Context, d *live.Deps) error
	}
	// each runs fn for the rows of a table that match the condition.
	each := func(table, where string, fn func(ctx context.Context, d *live.Deps, id int64) error) step {
		return step{table, func(ctx context.Context, d *live.Deps) error {
			list, err := apiwrite.Column[int64](ctx, d.DB, `SELECT r.id FROM `+table+` r WHERE `+where+` ORDER BY r.id`)
			for _, id := range list {
				if err == nil {
					err = fn(ctx, d, id)
				}
			}
			return err
		}}
	}
	trashed := `r.deleted_at IS NOT NULL`
	steps := []step{
		each("teams", `NOT EXISTS (SELECT 1 FROM team_user m JOIN users u ON u.id = m.user_id WHERE m.team_id = r.id)
 AND NOT EXISTS (SELECT 1 FROM servers s WHERE s.team_id = r.id AND s.deleted_at IS NULL)`, func(ctx context.Context, d *live.Deps, id int64) error {
			return teamrecords.Delete(ctx, d.Write, id)
		}),
		{"helper containers", cleanupHelpers},
		{"servers", deleteServers},
		each("application_deployment_queues", `NOT EXISTS (SELECT 1 FROM applications a WHERE a.id::text = r.application_id::text AND a.deleted_at IS NULL)`,
			func(ctx context.Context, d *live.Deps, id int64) error {
				_, err := d.DB.ExecContext(ctx, `DELETE FROM application_deployment_queues WHERE id = $1`, id)
				return err
			}),
		each("applications", trashed, deleteResource("Application")),
		each("application_previews", `r.deleted_at IS NULL AND NOT EXISTS (SELECT 1 FROM applications a WHERE a.id = r.application_id AND a.deleted_at IS NULL)`, deleteResource("ApplicationPreview")),
		each("application_previews", trashed, deleteResource("ApplicationPreview")),
	}
	for _, database := range databases {
		steps = append(steps, each(database.table, trashed, deleteResource(database.model)))
	}
	steps = append(steps,
		each("services", trashed, deleteResource("Service")),
		each("service_applications", trashed, erase("service_application")),
		each("service_databases", trashed, erase("service_database")),
		each("scheduled_tasks", `r.application_id IS NULL AND r.service_id IS NULL AND r.node_workload_id IS NULL
 OR r.application_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM applications a WHERE a.id = r.application_id AND a.deleted_at IS NULL)
 OR r.node_workload_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM node_workloads w WHERE w.id = r.node_workload_id)
 OR r.service_id IS NOT NULL AND `+noService, erase("scheduled_task")),
		step{"orphaned scheduled task executions", cleanupOrphanTaskExecutions},
		each("scheduled_database_backups", `NOT (`+backupHasServer()+`)`, erase("scheduled_database_backup")),
		each("applications", unplaced, deleteResource("Application")),
		each("standalone_postgresqls", `r.id <> 0 AND `+unplaced, deleteResource("StandalonePostgresql")),
		each("standalone_redis", unplaced, deleteResource("StandaloneRedis")),
		each("standalone_mongodbs", unplaced, deleteResource("StandaloneMongodb")),
		each("standalone_mysqls", unplaced, deleteResource("StandaloneMysql")),
		each("standalone_mariadbs", unplaced, deleteResource("StandaloneMariadb")),
		each("services", `r.deleted_at IS NULL AND (NOT EXISTS (SELECT 1 FROM environments e WHERE e.id = r.environment_id)
 OR NOT EXISTS (SELECT 1 FROM servers v WHERE v.id = r.server_id AND v.deleted_at IS NULL))`, deleteResource("Service")),
		each("service_applications", `r.deleted_at IS NULL AND `+noService, erase("service_application")),
		// A database of a Compose application has no service. It goes when its application is gone.
		each("service_databases", `r.deleted_at IS NULL AND `+noService+` AND NOT EXISTS (SELECT 1 FROM applications a WHERE a.id = r.application_id)`, erase("service_database")),
	)
	for _, s := range steps {
		if err := s.run(ctx, d); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("cleanup: cannot clean up stuck %s", s.name)
		}
	}
	return nil
}

// cleanupOrphanTaskExecutions removes the executions of scheduled tasks that no longer exist.
func cleanupOrphanTaskExecutions(ctx context.Context, d *live.Deps) error {
	_, err := d.DB.ExecContext(ctx, `DELETE FROM scheduled_task_executions WHERE scheduled_task_id NOT IN (SELECT id FROM scheduled_tasks)`)
	return err
}

func deleteResource(model string) func(context.Context, *live.Deps, int64) error {
	return func(ctx context.Context, d *live.Deps, id int64) error {
		return d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{"resource": handoff.Model(model, id)}})
	}
}

// erase deletes the row of a record with its model events.
func erase(kind string) func(context.Context, *live.Deps, int64) error {
	return func(ctx context.Context, d *live.Deps, id int64) error {
		return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			list, err := u.ListTrashed(kind, "id", "id=$1", id)
			if err != nil || len(list) == 0 {
				return err
			}
			return u.ForceDelete(list[0])
		})
	}
}

// backupHasServer tells if ScheduledDatabaseBackup::server() finds a server for the schedule r. A class that Go does not
// know makes PHP fail, so its schedule stays.
func backupHasServer() string {
	where, known := "false", `'App\Models\ServiceDatabase', 'App\Models\NodeWorkload'`
	for _, database := range databases {
		known += `, 'App\Models\` + database.model + `'`
		where += ` OR r.database_type = 'App\Models\` + database.model + `' AND EXISTS (SELECT 1 FROM ` + database.table + ` b
 WHERE b.id = r.database_id AND b.deleted_at IS NULL AND ` + serverOf("b") + `)`
	}
	where += ` OR r.database_type = 'App\Models\ServiceDatabase' AND EXISTS (SELECT 1 FROM service_databases b WHERE b.id = r.database_id AND b.deleted_at IS NULL
 AND CASE WHEN COALESCE(b.application_id, 0) <> 0 THEN EXISTS (SELECT 1 FROM applications a WHERE a.id = b.application_id AND a.deleted_at IS NULL AND ` + serverOf("a") + `)
 ELSE EXISTS (SELECT 1 FROM services a WHERE a.id = b.service_id AND a.deleted_at IS NULL AND ` + serverOf("a") + `) END)`
	where += ` OR r.database_type = 'App\Models\NodeWorkload' AND EXISTS (SELECT 1 FROM node_workloads w WHERE w.id = r.database_id)`
	return where + ` OR COALESCE(r.database_type, '') NOT IN ('', ` + known + `)`
}

// cleanupHelpers queues a cleanup for each server that works. On Coolify Cloud, only for paying teams.
func cleanupHelpers(ctx context.Context, d *live.Deps) error {
	list, err := models.Pluck[models.Server, int64](d.Write.Context(ctx), "id", "id", "true")
	if err != nil {
		return err
	}
	for _, id := range list {
		server, err := serverstate.Load(ctx, d.DB, id)
		if errors.Is(err, remote.ErrServerNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !(&serverstate.Env{}).Functional(server) {
			continue
		}
		if d.Instance.Cloud {
			subscription, err := models.FirstOwned[models.Subscription](d.Write.Context(ctx), server.TeamID, "id", "true")
			if err != nil {
				return err
			}
			if subscription == nil || !subscription.StripeInvoicePaid {
				continue
			}
		}
		if err := d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\CleanupHelperContainersJob`, Args: handoff.Args{"server": handoff.Model("Server", id)}}); err != nil {
			return err
		}
	}
	return nil
}

// deleteServers deletes the servers that are in the trash for a day. A newer one can still wait for its own job, which
// knows whether to remove the containers. Here they stay.
func deleteServers(ctx context.Context, d *live.Deps) error {
	list, err := models.Pluck[models.Server, int64](models.WithTrashed(d.Write.Context(ctx)), "id", "id", "deleted_at<$1", d.Now().UTC().AddDate(0, 0, -1).Format(datetime))
	if err != nil {
		return err
	}
	for _, id := range list {
		if err := misc.DeleteServer(ctx, d, id, false); err != nil {
			return err
		}
	}
	return nil
}
