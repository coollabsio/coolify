package deploysvc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/servicefiles"
	"app/internal/stopping"
)

func init() {
	live.RegisterAction(`Service\StartService`, startService)
	live.RegisterAction(`Service\RestartService`, restartService)
	live.RegisterAction(`Service\DeployServiceApplication`, deployServiceApplication)
}

const (
	scanDelay   = 30 * time.Second // ScanResourceImagesJob::START_DELAY_SECONDS
	imageVolume = `{"name":{{json .Name}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"imageVolumes":{{json .Config.Volumes}},"mounts":{{json .Mounts}}}`
)

// start is one start of a service or of one of its parts.
type start struct {
	*live.Deps
	files    *servicefiles.Files
	service  *apiwrite.Record
	server   *stopping.Server
	warnings []string // Of the parser.
	team     sql.NullInt64
	network  sql.NullString // Of the destination.
	drain    bool           // Containers of the destination server send their logs to coolify-log-drain.
	scan     bool           // Image scanning is on.
	commands []string
}

func startService(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Service                           handoff.ModelRef
		PullLatestImages, StopBeforeStart bool
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	_, err := Start(ctx, d, args.Service.ID, args.PullLatestImages, args.StopBeforeStart)
	return err
}

func restartService(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Service          handoff.ModelRef
		PullLatestImages bool
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	_, err := Start(ctx, d, args.Service.ID, args.PullLatestImages, true)
	return err
}

// Start is StartService::run(). It returns the ID of the activity.
func Start(ctx context.Context, d *live.Deps, id int64, pull, stopFirst bool) (int64, error) {
	s, err := prepare(ctx, d, id)
	if err != nil {
		return 0, err
	}
	// Read the secrets first: when the secret manager fails, the service keeps running.
	if err := s.files.Environment(ctx); err != nil {
		return 0, err
	}
	// Docker Compose recreates the containers, so a status check can find them stopped for a moment.
	for _, part := range s.files.Parts {
		if err := s.expectStop(ctx, part); err != nil {
			return 0, err
		}
	}
	if err := s.files.Save(ctx); err != nil {
		return 0, err
	}
	if err := d.Write.InTx(ctx, s.files.SaveHash); err != nil {
		return 0, err
	}
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, part := range s.files.Parts {
			if part.Model.Type != "service_application" {
				continue
			}
			// The model reads the endpoints of the application from the Compose file on each save.
			if _, err := compose.ParseDocument(s.service.Text("docker_compose_raw")); err != nil {
				return err
			}
			if err := part.Fill(apiwrite.M("restart_count", 0, "restart_limit_reached", false, "last_restart_at", nil, "last_restart_type", nil)); err != nil {
				return err
			}
			if err := u.Save(part); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}
	workdir, uuid, prefix := s.files.Workdir, s.service.UUID(), dockerconf.DockerConfigPrefix(s.server.Server.Server)
	s.add("echo 'Saved configuration files to "+workdir+".'", "touch "+workdir+"/.env")
	if err := s.reportFiles(ctx, nil); err != nil {
		return 0, err
	}
	// The commands reach the server on stdin, where a prompt of Docker Compose would read the next lines as the answer.
	// Without stdin it keeps the volumes. Never pass --yes: it deletes the data of a volume.
	composeCommand := prefix + "docker compose --project-directory " + workdir + " -f " + workdir + "/docker-compose.yml --project-name " + uuid
	if pull {
		s.add("echo 'Pulling images.'", composeCommand+" pull < /dev/null")
	}
	if err := s.pullPins(ctx, prefix); err != nil {
		return 0, err
	}
	if s.hasNetworks() {
		s.add("echo 'Creating Docker network.'", "docker network inspect "+uuid+" >/dev/null 2>&1 || docker network create --attachable "+uuid)
	}
	if stopFirst && !pull {
		// The stop removes every container, so no container keeps a deleted volume.
		s.stopAfterImageCheck(composeCommand)
	} else if err := s.removeOldVolumes(ctx, ""); err != nil {
		return 0, err
	}
	s.add("echo Starting service.")
	up := composeCommand + " up -d --remove-orphans --force-recreate --build"
	if s.connects() {
		// A container that needs this network while Docker Compose waits for its health never gets it after "up -d".
		s.add(up + " --no-start < /dev/null")
		services := compose.Services(s.service.Text("docker_compose"))
		for _, key := range services.Keys() {
			if err := s.connect(php.String(key), services.Get(key)); err != nil {
				return 0, err
			}
		}
		s.add(composeCommand + " start < /dev/null")
	} else {
		s.add(up + " < /dev/null")
	}
	s.add(remote.NetworkConnectCommand(uuid))
	if s.connects() && s.drain && !php.Blank(s.network.String) {
		s.add("docker network connect " + remote.Quote(s.network.String) + " coolify-log-drain >/dev/null 2>&1 || true")
	}
	if apiwrite.Bool(s.service.Raw("is_maintenance_enabled")) {
		// Domains can change with the Compose file, so the maintenance routes follow them.
		if err := proxy.SyncMaintenance(ctx, stops(d).Env, s.server.Server); ctx.Err() != nil {
			return 0, ctx.Err()
		} else if err != nil {
			log.Printf("the maintenance page update failed during the start of service %d", id)
		}
	}
	return s.run(ctx)
}

func deployServiceApplication(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		ServiceApplication             handoff.ModelRef
		PullLatestImages, ForceRebuild bool
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	part, _, err := loadPart(ctx, d, args.ServiceApplication)
	if err != nil {
		return err
	}
	s, err := prepare(ctx, d, part.ServiceID.Int64)
	if err != nil {
		return err
	}
	if err := stops(d).ExpectStopOf(ctx, part); err != nil {
		return err
	}
	if err := s.files.Save(ctx); err != nil {
		return err
	}
	if err := d.Write.InTx(ctx, s.files.SaveHash); err != nil {
		return err
	}
	workdir, prefix := s.files.Workdir, dockerconf.DockerConfigPrefix(s.server.Server.Server)
	project, name := remote.Quote(s.service.UUID()), remote.Quote(part.Name)
	s.add("echo "+remote.Quote("Saved configuration files to "+workdir+"."), "touch "+remote.Quote(workdir+"/.env"))
	if err := s.reportFiles(ctx, part); err != nil {
		return err
	}
	composeCommand := prefix + "docker compose --project-directory " + remote.Quote(workdir) + " -f " + remote.Quote(workdir+"/docker-compose.yml") + " --project-name " + project
	if args.PullLatestImages {
		s.add("echo Pulling image for service.", composeCommand+" pull "+name+" < /dev/null")
	}
	if err := s.pullPins(ctx, prefix); err != nil {
		return err
	}
	if s.hasNetworks() {
		s.add("echo Creating Docker network.", "docker network inspect "+project+" >/dev/null 2>&1 || docker network create --attachable "+project)
	}
	if err := s.removeOldVolumes(ctx, part.Name); err != nil {
		return err
	}
	up := composeCommand + " up -d --no-deps"
	if args.ForceRebuild {
		up += " --build"
	}
	if s.connects() {
		up += " --no-start"
	}
	s.add("echo Starting service container.", up+" "+name+" < /dev/null")
	if s.connects() {
		if err := s.connect(part.Name, compose.Services(s.service.Text("docker_compose")).Get(part.Name)); err != nil {
			return err
		}
		s.add("docker start " + remote.Quote(part.Name+"-"+s.service.UUID()) + " >/dev/null")
	}
	s.add(remote.NetworkConnectCommand(s.service.UUID()))
	_, err = s.run(ctx)
	return err
}

// prepare parses the Compose file and reads what the start needs.
func prepare(ctx context.Context, d *live.Deps, id int64) (*start, error) {
	s := &start{Deps: d}
	var unwritten *composestore.FilesError
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		// A queued job also gets a service in the trash.
		found, err := u.Exists("(SELECT 1 FROM services WHERE id=$1 FOR UPDATE) s", id)
		if err != nil {
			return err
		}
		if !found {
			return live.ErrMissingModel
		}
		s.service = u.New("service")
		s.service.SetRaw("id", id)
		s.service.Exists = true
		if err := u.Refresh(s.service); err != nil {
			return err
		}
		if s.server, err = stopping.LoadServer(ctx, d.DB, apiwrite.Int(s.service.Raw("server_id")), false); err != nil {
			return err
		}
		if s.server == nil {
			return stopping.ErrNoServer
		}
		parsed, err := composestore.LoadService(u, s.service)
		if err != nil {
			return err
		}
		if _, err := parsed.Parse(); errors.As(err, &unwritten) {
			return nil // PHP keeps the rows of the parse.
		} else if err != nil {
			return err
		}
		s.warnings = parsed.State.Warnings
		if err := u.Refresh(s.service); err != nil {
			return err
		}
		s.files, err = servicefiles.Read(u, s.service, s.server.Server.Server)
		if err != nil {
			return err
		}
		s.files.Reuse(parsed.Written)
		for _, part := range s.files.Parts {
			mounts, err := u.Exists("local_file_volumes WHERE resource_type=$1 AND resource_id=$2", part.Model.Class, part.ID())
			if err != nil {
				return err
			}
			if mounts {
				// The job marks each storage as a file or a directory, as it is on the server.
				u.Dispatch(handoff.Job{Class: `App\Jobs\ServerFilesFromServerJob`, Args: handoff.Args{"resource": model(part)}})
			}
		}
		return u.Tx.QueryRowContext(ctx, `SELECT p.team_id, coalesce(sd.network, wd.network), coalesce(t.logdrain_type, 'cloudwatch') <> 'cloudwatch', coalesce(t.is_image_scan_enabled, false)
 FROM services s LEFT JOIN environments e ON e.id=s.environment_id LEFT JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers sd ON sd.id=s.destination_id AND s.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers wd ON wd.id=s.destination_id AND s.destination_type='App\Models\SwarmDocker'
 LEFT JOIN server_settings t ON t.server_id=coalesce(sd.server_id, wd.server_id, s.server_id) WHERE s.id=$1`, id).
			Scan(&s.team, &s.network, &s.drain, &s.scan)
	})
	if err == nil && unwritten != nil {
		return s, unwritten.Err
	}
	return s, err
}

func model(rec *apiwrite.Record) handoff.ModelRef {
	return handoff.Model(handoff.ShortName(rec.Model.Class), rec.ID())
}

func (s *start) add(commands ...string) { s.commands = append(s.commands, commands...) }

func (s *start) connects() bool { return apiwrite.Bool(s.service.Raw("connect_to_docker_network")) }

func (s *start) hasNetworks() bool { return compose.HasNetworks(s.service.Text("docker_compose_raw")) }

func (s *start) expectStop(ctx context.Context, part *apiwrite.Record) error {
	return stops(s.Deps).ExpectStopOf(ctx, &stopping.ServicePart{Class: part.Model.Class, ID: part.ID()})
}

// reportFiles writes the missing content files of the parts, and shows them and the warnings of the parser in the log.
func (s *start) reportFiles(ctx context.Context, only *stopping.ServicePart) error {
	var part *apiwrite.Record
	if only != nil {
		for _, p := range s.files.Parts {
			if p.Model.Class == only.Class && p.ID() == only.ID {
				part = p
			}
		}
	}
	if only == nil || part != nil {
		written, err := s.files.EnsureContent(ctx, part)
		if err != nil {
			return err
		}
		s.add(written...)
	}
	for _, warning := range s.warnings {
		s.add("echo " + remote.Quote("Warning: "+warning))
	}
	return nil
}

// pullPins pulls the scanned builds of a security update after the usual pull, so they keep the tags of the file.
func (s *start) pullPins(ctx context.Context, prefix string) error {
	pins, err := dockerconf.TakePins(ctx, stops(s.Deps).Cache, s.service.Model.Class, s.service.ID())
	if err == nil {
		s.add(dockerconf.PullAllCommands(pins, prefix)...)
	}
	return err
}

// stopAfterImageCheck stops the containers only after Docker Compose has every image. If it cannot get one, the script
// ends there and the service keeps running.
func (s *start) stopAfterImageCheck(composeCommand string) {
	if len(s.files.Parts) == 0 {
		return
	}
	var names []string
	for _, part := range s.files.Parts {
		names = append(names, part.Text("name")+"-"+s.service.UUID())
	}
	s.add("echo 'Checking that all images are on the server.'", composeCommand+" up --no-start --no-recreate < /dev/null", "echo 'Stopping service.'")
	for _, command := range stopping.ServiceStopCommands(names, s.server.DockerVersion) {
		s.add(command + " || true")
	}
}

// removeOldVolumes removes the containers that would give a volume that the user deleted to their next container.
func (s *start) removeOldVolumes(ctx context.Context, only string) error {
	uuid := s.service.UUID()
	mounts, err := s.Remote.Run(ctx, s.server.Server.Server, []string{"docker ps -aq --filter " + remote.Quote("label=com.docker.compose.project="+uuid) +
		" | xargs -r docker inspect --format " + remote.Quote(imageVolume) + " 2>/dev/null || true"}, remote.Opts{IgnoreErrors: true, MaxAttempts: 1})
	if err != nil || php.StrTrim(mounts.Text) == "" {
		return err
	}
	services := compose.Services(s.service.Text("docker_compose"))
	if only != "" {
		services = services.Filter(func(name, _ any) bool { return php.String(name) == only })
	}
	var storages []string
	err = s.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.List("local_persistent_volume", "id", `resource_type='App\Models\ServiceApplication' AND resource_id IN (SELECT id FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL)
 OR resource_type='App\Models\ServiceDatabase' AND resource_id IN (SELECT id FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL)`, s.service.ID())
		for _, row := range rows {
			storages = append(storages, row.Text("name"))
		}
		return err
	})
	if err != nil {
		return err
	}
	for _, old := range compose.ContainersWithRemovedVolumes(mounts.Text, services, uuid, storages) {
		s.add("echo "+remote.Quote("Removing container "+old.Container+", so that it does not keep the deleted volume "+old.Volume+"."),
			// Without --time, Docker waits the stop_grace_period of the Compose file, as Docker Compose does.
			"docker stop "+remote.Quote(old.Container)+" || true", stopping.RemoveCommand(old.Container))
	}
	return nil
}

// connect connects a container to the network of the destination before it starts, unless it is connected already.
func (s *start) connect(name string, section any) error {
	if values, ok := section.(*php.Array); ok && values.Get("network_mode") != nil {
		return nil
	}
	if !s.network.Valid {
		return errors.New("the service has no destination")
	}
	network, container := remote.Quote(s.network.String), remote.Quote(name+"-"+s.service.UUID())
	s.add("docker container inspect --format '{{range $name, $_ := .NetworkSettings.Networks}}{{println $name}}{{end}}' " + container +
		" | grep -qxF " + network + " || docker network connect --alias " + container + " " + network + " " + container +
		" || echo " + remote.Quote("Warning: Could not connect "+name+" to the "+s.network.String+" network."))
	return nil
}

// run queues the commands as a process with a log, and then the scan of the images.
func (s *start) run(ctx context.Context) (id int64, err error) {
	queue := "high"
	if s.Instance.Cloud {
		queue = "deployments"
	}
	var team any
	if s.team.Valid {
		team = s.team.Int64
	}
	err = s.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		id, err = activity.Start(u, s.server.Server.Server, s.commands, activity.Options{TypeUUID: s.service.UUID(), Queue: queue, Timeout: activity.LongTimeout(),
			Event: "ServiceStartFinished", EventData: handoff.Args{"service_id": s.service.ID(), "team_id": team}})
		if err == nil && s.scan {
			u.Dispatch(handoff.Job{Class: `App\Jobs\ScanResourceImagesJob`, Delay: scanDelay, Args: handoff.Args{
				"resource": model(s.service), "deploymentQueueId": nil, "imageRefs": []string{}, "retryWhenImageMissing": true}})
		}
		return err
	})
	return id, err
}
