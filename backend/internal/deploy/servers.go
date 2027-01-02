package deploy

import (
	"errors"
	"log"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/connectioncheck"
	"app/internal/deployqueue"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/models"
)

// mustBuildElsewhere is mustBuildOnBuildServer().
func (d *deployment) mustBuildElsewhere() bool {
	return !d.server.canBuild() && d.supportsBuildServer()
}

// supportsBuildServer: Docker image applications build nothing, and Compose applications build where they run.
func (d *deployment) supportsBuildServer() bool {
	return d.buildPack != "dockerimage" && d.buildPack != "dockercompose"
}

func (d *deployment) registryImage() string { return d.application.Text("docker_registry_image_name") }

func (d *deployment) selectBuildServer() {
	d.buildServer = d.server
	// An additional server does not build: it pulls the image that the main server pushed.
	if d.isAdditionalServer && d.registryImage() != "" {
		// A forced rebuild would skip the registry pull. Compose applications build on each server that can build.
		if d.buildPack != "dockercompose" || !d.server.canBuild() {
			d.forceRebuild = false
		}
		d.line("Additional server: pulls the image from the registry, no build server needed.")
		return
	}
	elsewhere := d.mustBuildElsewhere()
	if !elsewhere && !(d.supportsBuildServer() && d.setting.IsBuildServerEnabled) {
		return
	}
	if elsewhere && !d.restartOnly && d.registryImage() == "" {
		throw(failure("The deployment server (%s) is set to deployments only, so this application is built on a build server. Set a Docker image name in the application's General settings so the deployment server can pull the built image.", d.server.Name))
	}
	var candidates []int64
	var fallback bool
	app := d.applicationModel()
	d.tx(func(u *apiwrite.Unit) (err error) {
		if candidates, err = deployqueue.BuildServers(u, app, d.server.ID); err != nil {
			return err
		}
		fallback, err = models.Value[models.Team, bool](u.Ctx, "is_build_server_fallback_enabled", "id=$1", d.team)
		return err
	})
	if len(candidates) == 0 {
		// A restart only rebuilds when the image is missing, so it may still run on the deployment server.
		if elsewhere && !d.restartOnly {
			throw(failure("The deployment server (%s) is set to deployments only, and no usable build server was found. Add a build server or change the server role.", d.server.Name))
		}
		// A restart that has to rebuild selects again in reuseImage().
		if !fallback && !d.restartOnly {
			throw(failure("No available dedicated build server was found. Enable a usable build server for this team or allow fallback to the deployment server in the team settings."))
		}
		d.line("No suitable build server found. Using the deployment server.")
		return
	}
	d.approveBuild()
	// The start of the deployment reserved a build server with a free slot. A forced start reserved none, and the
	// reserved server can become unusable before the job runs.
	var chosen int64
	if reserved := d.buildServerID(); reserved != nil && slices.Contains(candidates, *reserved) {
		chosen = *reserved
	} else {
		chosen = d.leastBusy(candidates)
	}
	d.buildServer = d.loadHost(chosen)
	if d.buildServer == nil {
		throw(errNoServer)
	}
	// Saved now: the cancel action looks for the helper container on this server.
	d.updateRow("build_server_id", chosen)
	d.line("%s", "Found a suitable build server ("+d.buildServer.Name+").")
	d.useBuildServer = true
}

// approveBuild checks the build settings again, because a member can change them while the deployment waits in the queue.
// It keeps the settings of the start, so that a change during the build does not count as deployed. The check uses the
// same snapshot, because a second read in this transaction can already see a change.
func (d *deployment) approveBuild() {
	var refusal string
	app := d.applicationModel()
	d.tx(func(u *apiwrite.Unit) error {
		limited, err := deployqueue.HasLimitedWriter(u, app)
		if err != nil || !limited && d.row.ConfigurationSnapshot == nil {
			return err
		}
		current, err := application.Snapshot(u, d.application)
		if err != nil {
			return err
		}
		if limited {
			d.startedWith = current
		}
		refusal, err = deployqueue.RefuseBuild(u, app, d.row, current, limited)
		return err
	})
	if refusal != "" {
		throw(failure("%s", refusal))
	}
}

func (d *deployment) buildServerID() *int64 {
	id, err := models.Value[models.ApplicationDeploymentQueue, *int64](d.Write.Context(d.ctx), "build_server_id", "id=$1", d.id)
	d.check(err)
	return id
}

// leastBusy prefers a server with a free build slot, then the fewest running builds, at random among equals.
func (d *deployment) leastBusy(servers []int64) int64 {
	type candidate struct {
		id           int64
		full         bool
		builds, slot int64
	}
	var all []candidate
	for _, id := range servers {
		c := candidate{id: id}
		d.check(d.DB.QueryRowContext(d.ctx, `SELECT t.concurrent_builds,(SELECT count(*) FROM application_deployment_queues q WHERE q.status='in_progress' AND q.deploy_started_at IS NULL
 AND (q.build_server_id=t.server_id OR q.server_id=t.server_id AND q.build_server_id IS NULL)) FROM server_settings t WHERE t.server_id=$1`, id).Scan(&c.slot, &c.builds))
		c.full = c.builds >= c.slot
		all = append(all, c)
	}
	rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	return slices.MinFunc(all, func(a, b candidate) int {
		if a.full != b.full {
			if a.full {
				return 1
			}
			return -1
		}
		return int(a.builds - b.builds)
	}).id
}

// networkHostFlags gives the --add-host flags for the build, from the containers on the destination network. A build
// server cannot reach these addresses, so it gets none.
func (d *deployment) networkHostFlags() string {
	if d.useBuildServer || !d.setting.IncludeNetworkHostsInBuild {
		return ""
	}
	output := d.instant(d.server, "docker network inspect "+remote.Quote(d.destination.Text("network"))+" -f '{{json .Containers}}' ")
	if output.Null {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimLeft(output.Text, "\n"), "\n")
	containers, _ := php.DecodeJSON(line).(*php.Array)
	if containers == nil {
		return ""
	}
	return d.addHostFlags(containers)
}

var (
	generatedName = regexp.MustCompile(`-\d{8}T\d{6}(-\d+)?$|-\d{12}$`)
	previewName   = regexp.MustCompile(`-pr-\d+$`)
)

// addHostFlags leaves out short-lived containers: BuildKit keys every RUN layer on the names, so a container that joins
// or leaves the network between two builds would force a full rebuild.
func (d *deployment) addHostFlags(containers *php.Array) string {
	var flags []string
	places := map[string]int{}
	for _, value := range containers.SortValues().Values() {
		container, _ := value.(*php.Array)
		if container == nil {
			continue
		}
		name, address := php.String(container.Get("Name")), php.String(container.Get("IPv4Address"))
		switch {
		case name == "coolify-proxy", name == "coolify-sentinel", name == "coolify-proxy-error-pages",
			generatedName.MatchString(name), previewName.MatchString(name), strings.HasPrefix(name, "backup-of-"), strings.HasPrefix(name, "s3-restore-"),
			!php.Truthy(name), !php.Truthy(address):
			continue
		}
		helper, err := models.Exists[models.ApplicationDeploymentQueue](d.Write.Context(d.ctx), "deployment_uuid=$1", name)
		d.check(err)
		if helper {
			continue
		}
		address, _, _ = strings.Cut(address, "/")
		flag := "--add-host " + name + ":" + address
		if at, found := places[name]; found {
			flags[at] = flag
			continue
		}
		places[name] = len(flags)
		flags = append(flags, flag)
	}
	return strings.Join(flags, " ")
}

// detectBuildKit is detectBuildKitCapabilities().
func (d *deployment) detectBuildKit() {
	d.buildkit, d.buildx, d.dockerSecrets = false, false, false
	on, name := d.server, "deployment server ("
	if d.useBuildServer {
		on, name = d.buildServer, "build server ("
	}
	name += on.Name + ")"
	supported := func(command, answer string) bool { return phpvalue.Trim(d.instant(on, command).Text) == answer }
	if e := attempt(func() {
		version := d.instant(on, "docker version --format '{{.Server.Version}}'").Text
		d.rememberDockerVersion(on, version)
		parts := strings.SplitN(version, ".", 3)
		major, minor := php.Int(parts[0]), 0
		if len(parts) > 1 {
			minor = php.Int(parts[1])
		}
		if major < 18 || major == 18 && minor < 9 {
			d.line("%s", "Docker "+version+" on "+name+" does not support BuildKit (requires 18.09+).")
			return
		}
		if supported("docker buildx version >/dev/null 2>&1 && echo 'available' || echo 'not-available'", "available") {
			d.buildkit, d.buildx = true, true
			d.line("%s", "Docker "+version+" with BuildKit and Buildx detected on "+name+".")
		} else if supported(`DOCKER_BUILDKIT=1 docker build --help 2>&1 | grep -q '\-\-progress' && echo 'supported' || echo 'not-supported'`, "supported") {
			d.buildkit = true
			d.line("%s", "Docker "+version+" with BuildKit support detected on "+name+".")
		} else {
			d.line("%s", "Docker "+version+" on "+name+" does not support BuildKit. Build output progress will be limited.")
		}
		if d.setting.UseBuildSecrets && d.buildkit {
			if supported("docker build --help 2>&1 | grep -q 'secret' && echo 'supported' || echo 'not-supported'", "supported") {
				d.dockerSecrets = true
				d.line("Build secrets are enabled and will be used for enhanced security.")
			} else {
				d.line("%s", "Docker on "+name+" does not support build secrets. Using traditional build arguments.")
			}
		}
	}); e != nil {
		d.buildkit, d.buildx, d.dockerSecrets = false, false, false
		d.line("%s", "Could not detect BuildKit capabilities on "+name+": "+e.message)
	}
}

func (d *deployment) rememberDockerVersion(on *host, version string) {
	d.tx(func(u *apiwrite.Unit) error {
		if err := models.Refresh(u.Ctx, on.settings); err != nil {
			return err
		}
		var parsed any
		if text := serverstate.ParseVersion(version); text != "" {
			parsed = text
		}
		return models.Update(u.Ctx, on.settings, apiwrite.M("docker_version", parsed, "docker_version_checked_at", d.Now()))
	})
}

// deployToAdditionalDestinations queues one deployment for each additional server, with the commit and the image tag of
// this one. It returns how many are queued.
func (d *deployment) deployToAdditionalDestinations() int {
	type destination struct{ id, server int64 }
	var all []destination
	d.tx(func(u *apiwrite.Unit) error {
		rows, err := u.Tx.QueryContext(u.Ctx, `SELECT s.id,s.server_id FROM standalone_dockers s JOIN additional_destinations a ON a.standalone_docker_id=s.id WHERE a.application_id=$1`, d.application.ID())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var one destination
			if err := rows.Scan(&one.id, &one.server); err != nil {
				return err
			}
			all = append(all, one)
		}
		return rows.Err()
	})
	if len(all) == 0 || d.pullRequest != 0 {
		return 0
	}
	if d.server.swarm() {
		d.line("Additional destinations are not supported in swarm mode.")
		return 0
	}
	if slices.ContainsFunc(all, func(one destination) bool { return one.id == d.destination.ID() }) {
		return 0
	}
	queued, app := 0, d.applicationModel()
	for _, one := range all {
		server := d.loadHost(one.server)
		if server == nil {
			throw(errNoServer)
		}
		if server.TeamID != d.mainServer.TeamID {
			d.line("%s", "Skipping deployment to "+server.Name+". Not in the same team?!")
			continue
		}
		uuid, err := apiwrite.NewPublicID()
		d.check(err)
		var result deployqueue.Result
		err = d.Write.InTx(d.ctx, func(u *apiwrite.Unit) error {
			rows, err := u.List("standalone_docker", "id", "id=$1", one.id)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return deployqueue.ErrDetached
			}
			result, err = deployqueue.Queue(u, deployqueue.Request{
				Application: app, UUID: uuid, Commit: d.commit, Webhook: d.row.IsWebhook, API: d.row.IsAPI, MCP: d.row.IsMCP,
				SkipLimits: true, WhileAttached: true, Server: server.row, Destination: rows[0], Rollback: d.rollback, ImageTag: d.row.DockerRegistryImageTag, ParentUUID: &d.uuid,
				// The deployment of the main server runs, so no push holds this one.
				WaitsForConfig: func(*apiwrite.Unit, *models.Application) (bool, error) { return false, nil },
			})
			return err
		})
		if errors.Is(err, deployqueue.ErrDetached) {
			d.line("%s", "Skipping deployment to "+server.Name+". The server was removed from the application.")
			continue
		}
		if err != nil {
			if d.ctx.Err() != nil {
				d.throw(err)
			}
			log.Printf("deploy: deployment %d cannot queue the deployment to server %d", d.id, server.ID)
			d.warn("%s", "Deployment to "+server.Name+" could not be started: "+err.Error())
			// A deployment that failed to dispatch has failed already. It counts for the combined notification.
			exists, err := models.Exists[models.ApplicationDeploymentQueue](d.Write.Context(d.ctx), "deployment_uuid=$1", uuid)
			d.check(err)
			if exists {
				queued++
			}
			continue
		}
		if result.Status != deployqueue.StatusQueued {
			d.warn("%s", "Deployment to "+server.Name+" was not queued: "+result.Message)
			// The server keeps the old version, so the notification reports a failure.
			d.check(d.env.Cache.Put(d.ctx, "multi-server-deployment-not-queued:"+d.uuid, "1", 24*time.Hour))
			continue
		}
		queued++
		d.line("%s", "Deployment to "+server.Name+". Logs: "+d.baseURL()+"/project/"+d.projectUUID+"/environment/"+d.environmentUUID+"/application/"+d.application.UUID()+"/deployment/"+uuid)
	}
	return queued
}

// baseURL is base_url().
func (d *deployment) baseURL() string {
	settings, err := notify.Settings(d.ctx, d.Deps)
	d.check(err)
	return notify.BaseURL(settings)
}

// recheckServer is the check of isFunctionalAfterRecheck(): one failed scheduled check can leave a server marked as
// unreachable, so it tests the connection now.
func (d *deployment) recheckServer() {
	s := d.server
	if s.Settings.Reachable || s.Settings.ForceDisabled || s.HasPlaceholderIP() {
		return
	}
	state, err := serverstate.Load(d.ctx, d.DB, s.ID)
	d.check(err)
	d.check(connectioncheck.Run(d.ctx, d.env, state))
	if s = d.loadHost(s.ID); s == nil {
		throw(errNoServer)
	}
	d.server, d.mainServer = s, s
}
