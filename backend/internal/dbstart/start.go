package dbstart

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/composestore"
	"app/internal/dbstart/certs"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/stopping"
	"app/models"
)

// start collects the commands of one start. They run as one script.
type start struct {
	Deps
	*Database
	tls          bool
	commands     []string
	remoteValues []string

	env       environment
	command   any // A string, a *php.Array, or nil for the command of the image.
	health    []string
	binds     []any
	afterPull []string
}

func (s *start) add(commands ...string) { s.commands = append(s.commands, commands...) }
func (s *start) composeFile() string    { return s.directory() + "/docker-compose.yml" }

func writeFile(path, content string) string {
	return "echo '" + base64.StdEncoding.EncodeToString([]byte(content)) + "' | base64 -d | tee " + path + " > /dev/null"
}

// Run is Start<Engine>::run(): it writes the Compose file of the database, starts the container and records the output
// in the activity.
func (d Deps) Run(ctx context.Context, db *Database, run *activity.StartRun) error {
	s := &start{Deps: d, Database: db, tls: db.certificateMount() != "" && apiwrite.Bool(db.Raw("enable_ssl"))}
	if err := s.prepare(ctx); err != nil {
		return err
	}
	if err := s.execute(ctx, run); err != nil {
		return err
	}
	s.scanImage(ctx)
	return nil
}

func (s *start) prepare(ctx context.Context) error {
	dir := s.directory()
	s.add("echo 'Starting database.'")
	if s.certificateMount() != "" {
		s.add("echo 'Creating directories.'")
	}
	if s.server.User == "root" && !s.is("influxdb") {
		s.add("mkdir -p /data/coolify && chmod 700 /data/coolify || true")
	}
	s.add("mkdir -p " + dir)
	if s.is("postgresql") {
		s.add("mkdir -p " + dir + "/docker-entrypoint-initdb.d/")
	}
	if s.certificateMount() != "" {
		s.add("echo 'Directories created successfully.'")
		if err := s.certificate(ctx); err != nil {
			return err
		}
	}

	var persistent []*models.LocalPersistentVolume
	var files []*models.LocalFileVolume
	if err := s.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		const mine = "resource_type=$1 AND resource_id=$2"
		if persistent, err = models.List[models.LocalPersistentVolume](u.Ctx, "id", mine, s.Model.Class, s.ID()); err == nil {
			files, err = models.List[models.LocalFileVolume](u.Ctx, "id", mine, s.Model.Class, s.ID())
		}
		return err
	}); err != nil {
		return err
	}
	content := dockerconf.Files{Remote: s.Remote, Queue: s.Queue, Crypt: s.Write.Crypt, Server: s.server.Server.Server, Directories: []string{dir}}
	if _, err := content.Ensure(ctx, files, func(message, _ string) { s.add("echo " + remote.Quote(message)) }); err != nil {
		return err
	}

	var compose string
	if err := s.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		variables, err := s.variables(u)
		if err != nil {
			return err
		}
		if err := s.configure(u, variables); err != nil {
			return err
		}
		compose, err = s.compose(u, persistent, files)
		return err
	}); err != nil {
		return err
	}
	pull, err := s.pullCommands(ctx)
	if err != nil {
		return err
	}
	seconds := 30
	if s.is("influxdb") {
		seconds = 10
	}
	s.add(writeFile(s.composeFile(), compose),
		"echo 'Resource name: "+apiwrite.Sanitize(s.Text("name"))+"\nLatest Deployment Date: "+s.Now().UTC().Format(time.DateTime)+"' | tee "+dir+"/README.md > /dev/null",
		"echo "+remote.Quote("Pulling "+s.Text("image")+" image."))
	s.add(pull...)
	s.add(s.afterPull...)
	s.add(stopping.StopCommand(seconds, s.UUID(), s.server.DockerVersion)+" 2>/dev/null || true",
		"docker rm -f "+s.UUID()+" 2>/dev/null || true",
		"docker compose -f "+s.composeFile()+" up -d", "echo 'Database started.'")
	return nil
}

// certificate removes the certificate of a database without TLS, or makes a missing one.
func (s *start) certificate(ctx context.Context) error {
	dir := s.directory()
	owner := certs.Database{Class: s.Model.Class, ID: s.ID(), UUID: s.UUID(), Directory: dir, Mount: s.certificateMount(), PEM: s.is("mongodb")}
	if !s.tls {
		s.add("rm -rf " + dir + "/ssl")
		return s.inTx(ctx, owner.Remove)
	}
	s.add("echo 'Setting up SSL for this database.'", "mkdir -p "+dir+"/ssl")
	ca, err := certs.EnsureCA(ctx, s.Env, s.server.Server.Server)
	if err != nil {
		return err
	}
	s.add(certs.CACommands(ca.Certificate)...)
	return s.inTx(ctx, func(u *apiwrite.Unit) error {
		found, err := owner.Has(u)
		if err != nil || found {
			return err
		}
		s.add("echo 'No SSL certificate found, generating new SSL certificate for this database.'")
		return owner.Create(u, s.server.Server.Server, ca)
	})
}

// inTx keeps the changes that change made before it found a file with a backup schedule.
func (s *start) inTx(ctx context.Context, change func(*apiwrite.Unit) error) error {
	var scheduled error
	err := s.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		err := change(u)
		if errors.Is(err, certs.ErrScheduled) {
			scheduled = err
			return nil
		}
		return err
	})
	return errors.Join(err, scheduled)
}

// column gives a value with the type that the Compose writer expects.
func (s *start) column(name string) any {
	value := s.Get(name)
	if number, ok := value.(int64); ok {
		return int(number)
	}
	return value
}

func (s *start) option(name string, fallback int) any {
	if value := s.column(name); value != nil {
		return value
	}
	return fallback
}

func (s *start) compose(u *apiwrite.Unit, persistent []*models.LocalPersistentVolume, files []*models.LocalFileVolume) (string, error) {
	uuid := s.UUID()
	sqlEngine := s.is("postgresql", "mysql", "mariadb")
	service := php.Map("image", s.Text("image"))
	if s.command != nil && !sqlEngine {
		service.Set("command", s.command)
	}
	service.Set("container_name", uuid)
	service.Set("environment", php.Strings(s.env...))
	service.Set("restart", "unless-stopped")
	service.Set("networks", php.Strings(s.network))
	if s.is("clickhouse") {
		service.Set("ulimits", php.Map("nofile", php.Map("soft", 262144, "hard", 262144)))
	}
	service.Set("labels", dockerconf.DatabaseLabels(uuid, s.Text("name"), s.project, s.environment, "standalone-"+s.engine))
	service.Set("healthcheck", php.Map(
		"test", php.Strings(s.health...),
		"interval", php.String(s.option("health_check_interval", 15))+"s",
		"timeout", php.String(s.option("health_check_timeout", 5))+"s",
		"retries", s.option("health_check_retries", 5),
		"start_period", php.String(s.option("health_check_start_period", 5))+"s",
	))
	service.Set("mem_limit", s.column("limits_memory"))
	service.Set("memswap_limit", s.column("limits_memory_swap"))
	service.Set("mem_swappiness", s.column("limits_memory_swappiness"))
	service.Set("mem_reservation", s.column("limits_memory_reservation"))
	service.Set("cpus", php.Float(s.column("limits_cpus")))
	service.Set("cpu_shares", s.column("limits_cpu_shares"))
	if cpus := s.column("limits_cpuset"); cpus != nil && (!s.is("postgresql") || !php.Blank(cpus)) {
		service.Set("cpuset", cpus)
	}
	if s.server.LogDrain.Valid && apiwrite.Bool(s.Raw("is_log_drain_enabled")) {
		settings, err := models.Find[models.ServerSetting](u.Ctx, s.server.Settings.ID)
		if err != nil || settings == nil {
			return "", errors.Join(err, errNoServer)
		}
		service.Set("logging", composestore.LogDrain(settings, u.Crypt))
	}
	if ports := s.Raw("ports_mappings"); ports != nil && !s.is("sqlite") {
		service.Set("ports", php.Strings(strings.Split(apiwrite.String(ports), ",")...))
	}
	mounts, names := dockerconf.VolumeMounts(persistent)
	for _, file := range files {
		mounts = append(mounts, file.FsPath+":"+phpvalue.OrEmpty(file.MountPath))
	}
	mounts = append(mounts, s.binds...)
	if len(mounts) > 0 || !s.is("sqlite") {
		service.Set("volumes", php.List(mounts...))
	}

	service = dockerconf.WithRunOptions(service, dockerconf.RunOptions(s.Text("custom_docker_run_options")), s.network)
	if s.command != nil && (sqlEngine || s.is("mongodb")) {
		service.Set("command", s.command)
	}
	if enabled := s.Raw("health_check_enabled"); enabled != nil && !apiwrite.Bool(enabled) {
		service.Delete("healthcheck")
	}
	document := php.Map("services", php.Map(uuid, service), "networks", php.Map(s.network, dockerconf.ExternalNetwork(s.network)))
	if names.Len() > 0 {
		document.Set("volumes", names)
	}
	return yaml.Dump(document, yaml.Options{Inline: 10, Indent: 4}), nil
}

func (s *start) pullCommands(ctx context.Context) ([]string, error) {
	pins, err := dockerconf.TakePins(ctx, s.Cache, s.Model.Class, s.ID())
	if err != nil {
		return nil, err
	}
	prefix := dockerconf.DockerConfigPrefix(s.server.Server.Server)
	if commands := dockerconf.PullCommands(pins, prefix, s.Text("image")); len(commands) > 0 {
		return commands, nil
	}
	return []string{prefix + "docker compose -f " + s.composeFile() + " pull"}, nil
}

// execute is DatabaseStartCommandExecutor. It redacts whole lines, so a secret in two chunks of output is found.
func (s *start) execute(ctx context.Context, run *activity.StartRun) error {
	commands := s.commands
	if s.server.User != "root" {
		commands = remote.SudoLines(commands, s.server.User)
	}
	if err := run.SetStatus(ctx, activity.InProgress); err != nil {
		return err
	}
	timeout := remote.ConfigFromEnv().CommandTimeout
	limited, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	pending := map[string]*string{}
	var streams []string // In the order of their first output.
	var failed error
	save := func(stream, text string) {
		if text == "" {
			return
		}
		if text = s.redact(text); text != "" {
			failed = errors.Join(failed, run.Append(ctx, stream, text))
		}
	}
	result, err := s.Remote.Stream(limited, s.server.Server.Server, strings.Join(commands, "\n"), remote.StreamOpts{RawStderr: true, OnOutput: func(stream, chunk string) {
		if pending[stream] == nil {
			pending[stream] = new(string)
			streams = append(streams, stream)
		}
		*pending[stream] += chunk
		save(stream, remote.TakeCompleteOutput(pending[stream], false))
	}})
	for _, stream := range streams {
		save(stream, remote.TakeCompleteOutput(pending[stream], true))
	}
	if limited.Err() != nil && ctx.Err() == nil {
		return fmt.Errorf("The command on the server timed out after %d seconds.", timeout)
	}
	if err := errors.Join(ctx.Err(), err, failed); err != nil {
		return err
	}
	status := activity.Finished
	if result.Code != 0 {
		status = activity.Failed
	}
	if err := run.SetStatus(ctx, status, "exitCode", int64(result.Code)); err != nil {
		return err
	}
	if result.Code != 0 {
		return errors.New(s.redact(result.Stderr))
	}
	return nil
}

func (s *start) redact(text string) string { return remote.Redact(text, nil, s.remoteValues) }

// scanImage queues a scan when the server scans images. A failure does not fail the start.
func (s *start) scanImage(ctx context.Context) {
	enabled, err := models.Value[models.ServerSetting, bool](s.Write.Context(ctx), "is_image_scan_enabled", "id=$1", s.server.Settings.ID)
	if err != nil || !enabled {
		return
	}
	_ = s.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\ScanResourceImagesJob`, Delay: 30 * time.Second, Args: handoff.Args{
		"resource": handoff.Model(s.class, s.ID()), "deploymentQueueId": nil, "imageRefs": []string{}, "retryWhenImageMissing": true,
	}})
}
