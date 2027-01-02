package containerstatus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"app/internal/handoff"
	"app/internal/serverstate"
	"app/internal/sqltext"
)

// projects joins each kind of resource, r, to its project, p.
var projects = func() map[string]struct{ table, joins sqltext.SQL } {
	of := map[string]struct{ table, joins sqltext.SQL }{
		"Application":        {"applications", "JOIN environments e ON e.id = r.environment_id"},
		"ApplicationPreview": {"application_previews", "JOIN applications a ON a.id = r.application_id AND a.deleted_at IS NULL JOIN environments e ON e.id = a.environment_id"},
		"ServiceApplication": {"service_applications", "JOIN services a ON a.id = r.service_id AND a.deleted_at IS NULL JOIN environments e ON e.id = a.environment_id"},
		"ServiceDatabase": {"service_databases", `LEFT JOIN services s ON s.id = r.service_id AND s.deleted_at IS NULL AND coalesce(r.application_id, 0) = 0
			LEFT JOIN applications a ON a.id = r.application_id AND a.deleted_at IS NULL JOIN environments e ON e.id = coalesce(a.environment_id, s.environment_id)`},
	}
	for _, database := range databases {
		of[database.model] = struct{ table, joins sqltext.SQL }{database.table, "JOIN environments e ON e.id = r.environment_id"}
	}
	return of
}()

// NotifyStopped is NotifyResourceStoppedJob::handle(): it tells the team about a resource that is still down and that
// Coolify did not stop. A resource that is gone sends nothing.
func NotifyStopped(ctx context.Context, env *serverstate.Env, ref handoff.ModelRef) error {
	kind, found := projects[ref.Model]
	if !found {
		return fmt.Errorf("containerstatus: %s has no status", ref.Model)
	}
	exited, err := isExited(ctx, env.DB, ref, kind.table)
	if err != nil || !exited {
		return err
	}
	if _, expected, err := env.Cache.Get(ctx, fmt.Sprintf(`resource-stop-expected:App\Models\%s:%d`, ref.Model, ref.ID)); err != nil || expected {
		return err
	}
	if deploying, err := isDeploying(ctx, env.DB, ref); err != nil || deploying {
		return err
	}
	var team int64
	err = env.DB.QueryRowContext(ctx, "SELECT t.id FROM "+kind.table+" r "+kind.joins+" JOIN projects p ON p.id = e.project_id JOIN teams t ON t.id = p.team_id WHERE r.id = $1", ref.ID).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return env.Notify(ctx, team, `Application\StatusChanged`, handoff.Args{"resource": ref})
}

// isExited tells whether the resource is down for another reason than its restart limit.
func isExited(ctx context.Context, db *sqltext.DB, ref handoff.ModelRef, table sqltext.SQL) (bool, error) {
	if ref.Model == "Application" {
		list, err := loadApplications(ctx, db, "r.id = $1", ref.ID)
		return len(list) > 0 && list[0].exited() && !list[0].limitReached, err
	}
	limit := sqltext.SQL("false")
	if ref.Model == "ApplicationPreview" || ref.Model == "ServiceApplication" {
		limit = "restart_limit_reached"
	}
	var status string
	var limited bool
	err := db.QueryRowContext(ctx, "SELECT coalesce(status, ''), "+limit+" FROM "+table+" WHERE deleted_at IS NULL AND id = $1", ref.ID).Scan(&status, &limited)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return strings.HasPrefix(status, "exited") && !limited, err
}

func isDeploying(ctx context.Context, db *sqltext.DB, ref handoff.ModelRef) (deploying bool, err error) {
	const active = "SELECT EXISTS (SELECT 1 FROM application_deployment_queues q WHERE q.status IN ('queued', 'in_progress') AND "
	switch ref.Model {
	case "Application":
		err = db.QueryRowContext(ctx, active+"q.application_id = $1::bigint::text AND q.pull_request_id = 0)", ref.ID).Scan(&deploying)
	case "ApplicationPreview":
		err = db.QueryRowContext(ctx, active+"(q.application_id, q.pull_request_id) = (SELECT p.application_id::text, p.pull_request_id FROM application_previews p WHERE p.id = $1))", ref.ID).Scan(&deploying)
	}
	return deploying, err
}
