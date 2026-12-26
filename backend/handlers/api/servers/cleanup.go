package servers

import (
	"database/sql"
	"net/http"
	"strconv"

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/schedule"
)

func executions(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, uuid string) (any, error) {
	ctx := r.Context()
	var id, total int64
	if err := db.QueryRowContext(ctx, `SELECT s.id,count(d.id) FROM servers s LEFT JOIN docker_cleanup_executions d ON d.server_id=s.id
   WHERE s.team_id=$1 AND s.uuid=$2 AND s.deleted_at IS NULL GROUP BY s.id`, p.TeamID, uuid).Scan(&id, &total); err != nil {
		return nil, err
	}
	limit, offset, failure := apipage.WithDefault(r.URL.RawQuery, 20)
	if failure != nil {
		w.WriteHeader(422)
		return failure, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT uuid,status,message,to_char(finished_at,'YYYY-MM-DD HH24:MI:SS'),
  to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
  FROM docker_cleanup_executions WHERE server_id=$1 ORDER BY created_at DESC,id DESC LIMIT $2 OFFSET $3`, id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []apiview.ServerObject{}
	for rows.Next() {
		var uuid, status, message, finished, created, updated *string
		if err := rows.Scan(&uuid, &status, &message, &finished, &created, &updated); err != nil {
			return nil, err
		}
		items = append(items, apiview.ServerObject{"uuid": uuid, "status": status, "message": message, "finished_at": finished, "created_at": created, "updated_at": updated})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
	return items, nil
}

var cleanupFields = []string{"docker_cleanup_frequency", "docker_cleanup_threshold", "force_docker_cleanup",
	"delete_unused_volumes", "delete_unused_networks", "disable_application_image_retention"}

func UpdateDockerCleanup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("docker_cleanup_frequency", "string"),
		apiwrite.F("docker_cleanup_threshold", "integer|min:1|max:99"),
		apiwrite.F("force_docker_cleanup", "boolean"),
		apiwrite.F("delete_unused_volumes", "boolean"),
		apiwrite.F("delete_unused_networks", "boolean"),
		apiwrite.F("disable_application_image_retention", "boolean"),
	).Extra(in, cleanupFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if in.Has("docker_cleanup_frequency") {
		if _, err := schedule.Parse(in.Text("docker_cleanup_frequency")); err != nil {
			return nil, apiwrite.InvalidField("docker_cleanup_frequency", "Invalid Cron / Human expression for Docker Cleanup Frequency.")
		}
	}
	if in.Boolean("delete_unused_volumes", false) && !apiwrite.Bool(settings.Get("delete_unused_volumes")) && !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Missing required permissions: deploy. Deleting unused volumes removes data on the server, so it needs a token with the deploy permission.")
	}
	if err := fill(settings, in, cleanupFields); err != nil {
		return nil, err
	}
	if err := c.Save(settings); err != nil {
		return nil, err
	}
	if err := c.Audit("api.server.docker_cleanup.updated", auditContext(c, server, "changed_fields", changed(in, cleanupFields))); err != nil {
		return nil, err
	}
	return reply(c, server, "docker-cleanup")
}

func RunDockerCleanup(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := find(c)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("delete_unused_volumes", "boolean"), apiwrite.F("delete_unused_networks", "boolean")).
		Extra(in, "delete_unused_volumes", "delete_unused_networks")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	settings, err := c.ServerSettings(server.ID())
	if err != nil {
		return nil, err
	}
	choose := func(field string) bool {
		if in.Has(field) {
			return in.Boolean(field, false)
		}
		return apiwrite.Bool(settings.Get(field))
	}
	volumes, networks := choose("delete_unused_volumes"), choose("delete_unused_networks")
	c.Dispatch(handoff.Job{Class: `App\Jobs\DockerCleanupJob`, Args: handoff.Args{
		"server": handoff.Model("Server", server.ID()), "manualCleanup": true, "deleteUnusedVolumes": volumes, "deleteUnusedNetworks": networks}})
	if err := c.Audit("api.server.docker_cleanup.run", auditContext(c, server, "delete_unused_volumes", volumes, "delete_unused_networks", networks)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Manual cleanup job started. Depending on the amount of data, this might take a while.")
}
