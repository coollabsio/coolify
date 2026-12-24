package storages

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/dockerconf"
	"app/internal/remote"
)

var errNoServer = errors.New("the resource of the storage has no server")

// Server is the main server of the resource.
func (f *File) Server() (*remote.Server, error) {
	id, err := f.server()
	if err != nil {
		return nil, err
	}
	if id == nil {
		return nil, errNoServer
	}
	return remote.LoadServer(f.unit.Ctx, f.unit.Tx, *id)
}

// Servers is servers(): the main server of the resource, and then the additional servers of an application.
func (f *File) Servers() ([]*remote.Server, error) {
	server, err := f.Server()
	if err != nil {
		return nil, err
	}
	servers := []*remote.Server{server}
	if f.Owner.Model.Type != "application" {
		return servers, nil
	}
	rows, err := f.unit.Tx.QueryContext(f.unit.Ctx, `SELECT s.id FROM additional_destinations a JOIN servers s ON s.id=a.server_id AND s.deleted_at IS NULL
 WHERE a.application_id=$1 AND s.id<>$2 GROUP BY s.id ORDER BY min(a.id)`, f.Owner.ID(), server.ID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for _, id := range ids {
		more, err := remote.LoadServer(f.unit.Ctx, f.unit.Tx, id)
		if err != nil {
			return nil, err
		}
		servers = append(servers, more)
	}
	return servers, nil
}

// On gives the commands for the storage on one server.
func (f *File) On(server *remote.Server) dockerconf.Files {
	files := dockerconf.Files{Remote: f.unit.Remote, Queue: f.unit.Queue, Server: server, Directories: f.Directories()}
	if f.UsesBindSource() {
		files.Bind = func(ctx context.Context, _ *apiwrite.Record) (string, bool, error) {
			path, err := f.bindPath(ctx, files)
			return path, true, err
		}
	}
	return files
}

// Delete is deleteStorageOnServer() without a server: each server of the resource gets the commands, and then the
// first error is returned.
func (f *File) Delete() error {
	servers, err := f.Servers()
	if err != nil {
		return err
	}
	// The rows must not stay locked during the commands.
	if err := f.unit.Commit(); err != nil {
		return err
	}
	var first error
	for _, server := range servers {
		if err := f.On(server).Delete(f.unit.Ctx, f.Record); first == nil {
			first = err
		}
	}
	return first
}

// bindPath is composeBindHostPath().
func (f *File) bindPath(ctx context.Context, files dockerconf.Files) (string, error) {
	source := f.Text("fs_path")
	if err := compose.CheckBindSource(source); err != nil {
		return "", err
	}
	if f.Resource != f.Owner || !strings.Contains(source, "$") {
		return files.ServiceBind(ctx, f.Owner.UUID(), f.partName(), source, f.Text("mount_path"))
	}
	return f.applicationBind(ctx, files.Server)
}

// applicationBind is ComposeBindPathResolver::resolve() for an application outside of a deployment.
func (f *File) applicationBind(ctx context.Context, server *remote.Server) (string, error) {
	workdir, source := Workdir(f.Owner), f.Text("fs_path")
	run := func(command string) (string, error) {
		out, err := f.unit.Remote.Run(ctx, server, []string{command}, remote.Opts{})
		return out.Text, err
	}
	var service string
	if names := compose.FileServices(f.Owner.Text("docker_compose"), f.Text("mount_path"), []string{source}); len(names) == 1 {
		service = names[0]
	}
	settings, err := f.unit.List("application_setting", "id", "application_id=$1", f.Owner.ID())
	if err != nil {
		return "", err
	}
	isRaw, keepsRepository := false, false
	if len(settings) > 0 {
		isRaw, keepsRepository = apiwrite.Bool(settings[0].Raw("is_raw_compose_deployment_enabled")), apiwrite.Bool(settings[0].Raw("is_preserve_repository_enabled"))
	}
	projectDirectory := workdir
	if !isRaw && !keepsRepository {
		// The helper container of the last deployment used its own project directory.
		deployment, found, err := f.lastDeployment("deployment_uuid", server.ID, " AND status='finished' AND pull_request_id=0 AND restart_only=false")
		if err != nil {
			return "", err
		}
		if found {
			projectDirectory = "/artifacts/" + deployment + strings.TrimRight(f.Owner.Text("base_directory"), "/")
		}
	}
	environment := workdir + "/.env-main"
	exists, err := run("test -f " + remote.Quote(environment) + " && echo OK || echo NOK")
	if err != nil {
		return "", err
	}
	if exists != "OK" {
		environment = workdir + "/.env"
		pullRequest, found, err := f.lastDeployment("pull_request_id::text", server.ID, "")
		if err != nil {
			return "", err
		}
		if found && pullRequest != "0" {
			return "", errors.New("The main Compose environment file is unavailable after a preview deployment. Redeploy the main application.")
		}
	}
	command := "docker compose --project-directory " + remote.Quote(projectDirectory)
	if !isRaw {
		command += " --project-name " + remote.Quote(f.Owner.UUID())
	}
	command += " -f " + remote.Quote(workdir+"/docker-compose.yaml") + " --env-file " + remote.Quote(environment) + " config --format json"
	var output string
	if projectDirectory == workdir {
		output, err = run(command)
	} else if output, err = run(command + " --no-env-resolution"); err != nil && strings.Contains(err.Error(), "unknown flag") {
		// Docker Compose before v2.35.0 does not know the flag.
		output, err = run(command)
	}
	if err != nil {
		return "", err
	}
	path, err := compose.BindSource(output, service, f.Text("mount_path"))
	if err != nil {
		return "", err
	}
	if path, err = dockerconf.BindPath(path); err == nil && path == "/" {
		err = errors.New("Docker Compose returned a root-dangerous bind source.")
	}
	return path, err
}

func (f *File) lastDeployment(column string, server int64, where string) (value string, found bool, err error) {
	err = f.unit.Tx.QueryRowContext(f.unit.Ctx, "SELECT "+column+" FROM application_deployment_queues WHERE application_id=$1 AND server_id=$2"+where+" ORDER BY id DESC LIMIT 1",
		strconv.FormatInt(f.Owner.ID(), 10), server).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}
