package containerstatus

import (
	"context"
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/serverstate"
)

// decodeLines is format_docker_command_output_to_json(): a line that is not JSON gives no containers.
func decodeLines(output string) []Container {
	var containers []Container
	for line := range strings.SplitSeq(output, "\n") {
		if line == "" || line == "0" {
			continue
		}
		value, err := apiwrite.Decode([]byte(line))
		if err != nil {
			return nil
		}
		m, _ := value.(*apiwrite.Map)
		containers = append(containers, Container{m})
	}
	return containers
}

// ownContainersScript inspects the running containers of an application without the ones of its previews.
func ownContainersScript(uuid string) string {
	list := func(filters ...string) string {
		command := "docker ps"
		for _, filter := range append(filters, "label=coolify.pullRequestId=0") {
			command += " --filter " + remote.Quote(filter)
		}
		return command + " --format '{{.ID}}'"
	}
	script := "container_ids=$({ " + strings.Join([]string{
		list("label=coolify.applicationUuid=" + uuid),
		list("label=coolify.applicationId", "label=com.docker.compose.project="+uuid),
		list("label=coolify.applicationId", "name="+uuid),
	}, "; ") + "; } | sort -u)" + `; [ -z "$container_ids" ] || docker container inspect $container_ids --format '{{json .}}'`
	return "sh -c " + remote.Quote(script)
}

// complexCheck is ComplexStatusCheck: it reads the status of an application on its additional servers and on its main server.
func complexCheck(ctx context.Context, env *serverstate.Env, app *Resource) error {
	var servers []int64
	err := query(ctx, env.DB, `SELECT a.server_id FROM additional_destinations a JOIN servers s ON s.id = a.server_id AND s.deleted_at IS NULL WHERE a.application_id = $1 ORDER BY a.id`,
		[]any{app.ID}, func(rows scanner) error {
			var id int64
			err := rows.Scan(&id)
			servers = append(servers, id)
			return err
		})
	if err != nil {
		return err
	}
	var main int64
	err = env.DB.QueryRowContext(ctx, `SELECT coalesce(d.server_id, w.server_id) FROM applications r
		LEFT JOIN standalone_dockers d ON r.destination_type = 'App\Models\StandaloneDocker' AND d.id = r.destination_id
		LEFT JOIN swarm_dockers w ON r.destination_type = 'App\Models\SwarmDocker' AND w.id = r.destination_id WHERE r.id = $1`, app.ID).Scan(&main)
	if err != nil {
		return err
	}
	app.merged = true
	for _, id := range append(servers, main) {
		server, err := serverstate.Load(ctx, env.DB, id)
		if err != nil {
			return errors.Join(errors.New("the server of the application is gone"), err)
		}
		status := "exited"
		if env.Functional(server) {
			output, err := env.Remote.Run(ctx, server.Server, []string{ownContainersScript(app.UUID)}, remote.Opts{IgnoreErrors: true})
			if err != nil {
				return err
			}
			if containers := decodeLines(output.Text); len(containers) > 0 {
				// PHP reads the Compose service with the wrong key, so a container that is excluded from the
				// health check counts too.
				status = aggregateContainers(containers)
				if id == main && status == app.status() {
					continue
				}
			}
		}
		if id == main {
			err = app.save(ctx, env, changes{status: &status})
		} else {
			_, err = env.DB.ExecContext(ctx, `UPDATE additional_destinations SET status = $3 WHERE application_id = $1 AND server_id = $2`, app.ID, id, status)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
