// Package deploy runs one application deployment on real servers. It is a port of App\Jobs\ApplicationDeploymentJob:
// the same commands, files, log lines, status changes, events and notifications, in the same order.
//
// The job stops at the first error from almost every step, and a few steps catch errors. As in PHP, a step throws:
// it panics with an *exception that attempt() catches (see exception.go). No panic leaves the package.
package deploy

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/storages"
	"app/models"
)

const (
	buildTimeEnvPath      = application.BuildTimeEnvPath
	buildTimeShellEnvPath = "/artifacts/build-time-shell.env"
	buildTimeEnvLauncher  = "/artifacts/run-with-build-time-env"
	buildScriptPath       = "/artifacts/build.sh"
	helperDockerConfig    = "/root/.docker"
)

// host is a server with its rows. The records are read once, at the start of the deployment.
type host struct {
	*remote.Server
	row      *models.Server
	settings *models.ServerSetting
}

func (h *host) swarm() bool {
	return h.settings.IsSwarmManager || h.settings.IsSwarmWorker
}

// canBuild is canBuildApplications().
func (h *host) canBuild() bool { return phpvalue.OrEmpty(h.settings.ServerRole) != "deployment" }

func (h *host) functional() bool {
	return h.Settings.Reachable && h.Settings.Usable && !h.Settings.ForceDisabled && !h.HasPlaceholderIP()
}

// core is what the constructor of the PHP job sets. failed() starts again from it.
type core struct {
	uuid        string // deployment_uuid
	pullRequest int64
	commit      string
	rollback    bool

	forceRebuild    bool
	disableCache    bool // disableBuildCache
	restartOnly     bool
	isRestart       bool // The deployment is a restart, also for build packs that run a regular deployment for it.
	onlyThisServer  bool
	previewImageTag string // dockerImagePreviewTag
	gitType         string

	server     *host // Where the commands run now. It is the build server during a build there.
	mainServer *host // Where the application runs.
	timeout    time.Duration

	destination        *apiwrite.Record // standalone_docker or swarm_docker
	isAdditionalServer bool
	preserveRepository bool
	basedir, workdir   string
	configurationDir   string
	debug              bool
	containerName      string
	dockerfileLocation string
	composeLocation    string // docker_compose_location
	buildPack          string
	application        *apiwrite.Record
	setting            *models.ApplicationSetting
	preview            *models.ApplicationPreview // nil without a preview
	source             *apiwrite.Record           // github_app, gitlab_app or gitea_app. nil is "other".
	team, project      int64
	projectUUID        string
	environmentUUID    string
	teamName           string
}

// deployment is the state of one run. Fields have the name of the PHP property in camelCase, or a comment.
type deployment struct {
	*live.Deps
	core
	ctx context.Context
	id  int64
	row *models.ApplicationDeploymentQueue
	log *deployqueue.Log
	env *serverstate.Env

	batch   int64 // batch_counter
	saved   map[string]string
	secrets *logSecrets
	// Values of the secret manager, which no log can show.
	remoteValues []string

	dockerImage, dockerImageTag string
	buildServer                 *host
	useBuildServer              bool
	startedWith                 *apiwrite.Map // The configuration at the start of a build on a build server, see approveBuild().
	currentContainer            string        // currently_running_container_name
	containersBefore            []string      // containerNamesBeforeRollingUpdate, nil when unknown

	buildImageName, productionImageName string

	buildArgs    *php.Array // build_args
	envArgs      *php.Array // env_args
	buildSecrets string     // build_secrets: the flags of the docker build
	// composeScopes is compose_environment_scopes, nil until it is read.
	composeScopes *php.Array

	compose                 *php.Array // docker_compose
	generatedCompose        string     // generated_docker_compose
	composeBuildFingerprint string
	nixpacksPlan            string
	nixpacksPlanJSON        *php.Array
	nixpacksType            string
	composeStartCommand     string // docker_compose_custom_start_command
	composeBuildCommand     string // docker_compose_custom_build_command

	addHosts    string
	buildTarget string // " --target x " or ""

	secretsHashKey string
	healthcheckURL string // full_healthcheck_url

	serverUser       string
	serverUserHome   string
	dockerConfigDir  string // dockerConfigPath, "" is null
	customPort       string
	customRepository string
	fullRepoURL      string
	branch           string
	coolifyVariables string

	workdirOutsideRepository bool

	buildkit, buildx, dockerSecrets bool // dockerBuildkitSupported, dockerBuildxAvailable, dockerSecretsSupported
	useBuildtimeLauncher            bool // useBuildtimeEnvironmentLauncher
	skipBuild                       bool

	helperSecretKeys []string // helperBuildSecretEnvironmentKeys

	environmentState
	composeState
	gitState
	buildState
	rollingState
	gateState
}

var (
	filePath         = regexp.MustCompile(`^/[a-zA-Z0-9._\-/~@+]+$`)
	dockerTarget     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	safeCommand      = regexp.MustCompile("^(?:[ \\t]+|&&|\\|\\||\"[^\"$`\\\\\\n\\r]*\"|'[^'\\n\\r]*'|[a-zA-Z0-9._\\-/=:@,+\\[\\]{}#%^~*?!]+)+$")
	validContainer   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	errNoServer      = errors.New(`Attempt to read property "settings" on null`)
	errNoDestination = errors.New(`Attempt to read property "server" on null`)
)

func validatePath(value, field string) string {
	if !filePath.MatchString(value) {
		throw(runtimeError("Invalid %s: contains forbidden characters.", field))
	}
	if strings.Contains(value, "..") {
		throw(runtimeError("Invalid %s: path traversal detected.", field))
	}
	return value
}

func validateCommand(value, field string) string {
	if !safeCommand.MatchString(value) {
		throw(runtimeError("Invalid %s: contains forbidden shell characters.", field))
	}
	return value
}

func validateContainerName(name string) string {
	if !validContainer.MatchString(name) {
		throw(runtimeError("Invalid container name: contains forbidden characters."))
	}
	return name
}

func yes(rec *apiwrite.Record, field string) bool { return apiwrite.Bool(rec.Get(field)) }

// withPreviewSuffix is addPreviewDeploymentSuffix().
func withPreviewSuffix(name string, pullRequest int64) string {
	if pullRequest == 0 {
		return name
	}
	return name + "-pr-" + php.String(int(pullRequest))
}

// inHelper is executeInDocker() for the helper container.
func (d *deployment) inHelper(command string) string { return inDocker(d.uuid, command) }

// inDocker is executeInDocker().
func inDocker(container, command string) string {
	return "docker exec " + container + " bash -c '" + strings.ReplaceAll(command, "'", `'\''`) + "'"
}

// loadHost reads a server. trashed servers are nil.
func (d *deployment) loadHost(id int64) *host {
	h := &host{}
	d.tx(func(u *apiwrite.Unit) error {
		var err error
		if h.row, err = models.Find[models.Server](u.Ctx, id); err != nil || h.row == nil {
			return err
		}
		if h.settings, err = models.Load[models.ServerSetting](u.Ctx, "server_id=$1", id); err != nil {
			return err
		}
		h.Server, err = remote.LoadServer(u.Ctx, u.Tx, id)
		return err
	})
	if h.Server == nil {
		return nil
	}
	return h
}

// construct is the constructor of the job. It has the side effects of PHP: it gives the preview its domain and
// updates the comment on the pull request.
func (d *deployment) construct() {
	var swarm bool
	d.tx(func(u *apiwrite.Unit) (err error) {
		if d.row, err = models.Find[models.ApplicationDeploymentQueue](u.Ctx, d.id); err != nil {
			return err
		}
		if d.row == nil {
			return live.ErrMissingModel
		}
		if d.application, err = applicationOf(u, d.row, false); err != nil {
			return err
		}
		if d.application == nil {
			return live.ErrMissingModel
		}
		if d.setting, err = models.Load[models.ApplicationSetting](u.Ctx, "application_id=$1", d.application.ID()); err != nil {
			return err
		}
		return u.Tx.QueryRowContext(u.Ctx, `SELECT p.team_id,p.id,p.uuid,e.uuid,t.name FROM environments e JOIN projects p ON p.id=e.project_id JOIN teams t ON t.id=p.team_id WHERE e.id=$1`,
			d.application.Raw("environment_id")).Scan(&d.team, &d.project, &d.projectUUID, &d.environmentUUID, &d.teamName)
	})
	app := d.application
	d.log = deployqueue.LogOf(d.row)
	d.buildPack = app.Text("build_pack")
	d.uuid = d.row.DeploymentUUID
	d.pullRequest = d.row.PullRequestID
	commit, err := deployqueue.GitRef(d.row.Commit, "deployment commit")
	if err != nil {
		throw(&exception{class: "Exception", message: err.Error()})
	}
	d.commit = commit
	d.rollback = d.row.Rollback
	d.disableCache = d.setting.DisableBuildCache
	d.forceRebuild = d.row.ForceRebuild
	d.isRestart = d.row.RestartOnly
	// A restart reuses the existing image. When a restart must build, the build turns the cache off again.
	if d.disableCache && !d.isRestart {
		d.forceRebuild = true
	}
	// These build packs need the cloned repository to start, so a restart runs a regular deployment.
	d.restartOnly = d.isRestart && d.buildPack != "dockerimage" && d.buildPack != "dockerfile" && d.buildPack != "dockercompose" && !yes(app, "is_archive_source")
	d.onlyThisServer = d.row.OnlyThisServer
	d.previewImageTag = phpvalue.OrEmpty(d.row.DockerRegistryImageTag)
	d.validateRegistryImageConfiguration()
	d.gitType = phpvalue.OrEmpty(d.row.GitType)
	d.loadSource()

	kind := "standalone_docker"
	server := d.loadHost(idOr(d.row.ServerID, 0))
	if server == nil {
		throw(errNoServer)
	}
	if swarm = server.swarm(); swarm {
		kind = "swarm_docker"
	}
	d.timeout = time.Duration(server.settings.DynamicTimeout) * time.Second
	d.tx(func(u *apiwrite.Unit) error {
		rows, err := u.List(kind, "id", "id=$1 AND server_id=$2", d.row.DestinationID, server.ID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errNoDestination
		}
		d.destination = rows[0]
		d.isAdditionalServer, err = u.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.application_id=$1 AND d.server_id=$2", app.ID(), server.ID)
		return err
	})
	d.server, d.mainServer = server, server
	d.preserveRepository = d.setting.IsPreserveRepositoryEnabled

	d.basedir = "/artifacts/" + d.uuid
	base := app.Text("base_directory")
	if php.Truthy(base) && base != "/" {
		validatePath(base, "base_directory")
	}
	d.workdir = d.basedir + strings.TrimRight(base, "/")
	d.configurationDir = withPreviewSuffix(storages.Workdir(app), d.pullRequest)
	d.debug = d.setting.IsDebugEnabled
	d.containerName = d.newContainerName()
	d.dockerfileLocation, d.composeLocation = "/Dockerfile", "/docker-compose.yaml"

	if d.pullRequest == 0 {
		return
	}
	model := d.applicationModel()
	d.tx(func(u *apiwrite.Unit) (err error) {
		if d.preview, err = previews.Find(u, model, d.pullRequest); err != nil || d.preview == nil {
			return err
		}
		if d.buildPack == "dockerimage" && d.previewImageTag == "" {
			d.previewImageTag = phpvalue.OrEmpty(d.preview.DockerRegistryImageTag)
		}
		if err := previews.GenerateDomain(u, model, d.preview, compose.PreviewDomains{KeepExisting: true}); err != nil {
			return err
		}
		// The domain of a Compose preview also changes the application.
		d.application, err = models.Record(u.Ctx, model)
		return err
	})
	if d.githubApp() {
		d.updatePullRequest("in_progress")
	}
	if d.buildPack == "dockerfile" && php.Truthy(app.Text("dockerfile_location")) {
		d.dockerfileLocation = validatePath(app.Text("dockerfile_location"), "dockerfile_location")
	}
}

// applicationOf reads the application of a deployment. It is nil when it does not exist.
func applicationOf(u *apiwrite.Unit, row *models.ApplicationDeploymentQueue, trashed bool) (*apiwrite.Record, error) {
	app, err := deployqueue.Application(u, row, trashed)
	if err != nil || app == nil {
		return nil, err
	}
	return models.Record(u.Ctx, app)
}

// applicationModel is the typed application, with the values that the deployment changed.
func (d *deployment) applicationModel() *models.Application {
	app, err := models.Of[models.Application](d.application)
	d.check(err)
	return app
}

// loadSource reads the Git source of the application. Without one, the source is "other".
func (d *deployment) loadSource() {
	kinds := map[string]string{`App\Models\GithubApp`: "github_app", `App\Models\GitlabApp`: "gitlab_app", `App\Models\GiteaApp`: "gitea_app"}
	kind := kinds[d.application.Text("source_type")]
	if kind == "" || d.application.Raw("source_id") == nil {
		return
	}
	d.tx(func(u *apiwrite.Unit) error {
		rows, err := u.List(kind, "id", "id=$1", d.application.Raw("source_id"))
		if err == nil && len(rows) > 0 {
			d.source = rows[0]
		}
		return err
	})
}

func (d *deployment) githubApp() bool { return d.source != nil && d.source.Model.Type == "github_app" }

// newContainerName is generateApplicationContainerName().
func (d *deployment) newContainerName() string {
	uuid := d.application.UUID()
	or := func(value string) string {
		if php.Truthy(value) {
			return value
		}
		return uuid
	}
	consistent := d.setting.IsConsistentContainerNameEnabled
	name := uuid
	if consistent {
		name = or(phpvalue.OrEmpty(d.setting.CustomInternalName))
	}
	switch {
	case d.pullRequest != 0:
		return withPreviewSuffix(name, d.pullRequest)
	case consistent:
		return name
	}
	stamp := d.Now().UTC().Format("20060102T150405")
	if d.server.swarm() {
		// A service is named <uuid>_<name>, and Docker allows 63 characters. The longer time makes it 65.
		stamp = strings.ReplaceAll(d.Now().UTC().Format("150405.000000"), ".", "")
	}
	return or(phpvalue.OrEmpty(d.setting.CustomContainerNamePrefix)) + "-" + stamp
}

// updatePullRequest queues the job that updates the comment of Coolify on the pull request.
func (d *deployment) updatePullRequest(status string) {
	args := handoff.Args{"application": handoff.Model("Application", d.application.ID()), "status": status, "deployment_uuid": d.uuid}
	if d.preview != nil {
		args["preview"] = handoff.Model("ApplicationPreview", d.preview.ID)
	}
	d.dispatch(handoff.Job{Class: `App\Jobs\ApplicationPullRequestUpdateJob`, Args: args})
}

func (d *deployment) dispatch(job handoff.Job) {
	if err := d.Queue.Push(d.ctx, job); err != nil {
		d.throw(err)
	}
}

// filled is `str($value)->isNotEmpty()`.
func filled(value string) bool { return value != "" }

// trim is trim() of PHP.
func trim(value string) string { return phpvalue.Trim(value) }
