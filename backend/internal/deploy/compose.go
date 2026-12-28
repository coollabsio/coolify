package deploy

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/composestore"
	"app/internal/deployqueue"
	"app/internal/envvars"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/storages"
)

// composeState holds the fields that only this part of the job uses.
type composeState struct {
	// fromPullRequest is usesPullRequestComposeFile of the application: the Compose file is only for this deployment.
	fromPullRequest bool
}

// deployCompose is deploy_docker_compose_buildpack().
func (d *deployment) deployCompose() {
	app := d.application
	if location := app.Text("docker_compose_location"); php.Truthy(location) {
		d.composeLocation = validatePath(location, "docker_compose_location")
	}
	inProject := func(field, directory string) string {
		text := app.Text(field)
		if !php.Truthy(text) {
			return ""
		}
		validateCommand(text, field)
		if strings.Contains(text, "--project-directory") {
			return text
		}
		return strings.Replace(text, "compose", "compose --project-directory "+directory, 1)
	}
	startDirectory := d.workdir
	if d.preserveRepository {
		startDirectory = d.configurationDir
	}
	d.composeStartCommand = inProject("docker_compose_custom_start_command", startDirectory)
	d.composeBuildCommand = inProject("docker_compose_custom_build_command", d.workdir)
	if d.pullRequest == 0 {
		d.line("%s", "Starting deployment of "+app.Text("name")+" to "+d.server.Name+".")
	} else {
		d.line("%s", "Starting pull request (#"+php.String(int(d.pullRequest))+") deployment of "+d.customRepository+":"+app.Text("git_branch")+" to "+d.server.Name+".")
	}
	if d.previewMayComeFromFork() {
		d.ensureComposeCommandsReadOnlyCoolifyFiles()
	}
	d.prepareBuilder(true)
	d.checkGit()
	d.cloneRepository()
	// Before cleanupGit: the includes of the Compose file are read from the Git objects of the checkout.
	d.loadComposeFile()
	d.generateImageNames()
	d.cleanupGit()
	d.validateEnvironmentVariableKeys(true)
	d.generateBuildEnvironment()
	d.forgetStaleImageOverrides()

	raw := d.rawCompose()
	usesSecrets := d.dockerSecrets && php.Truthy(d.buildSecrets)
	var file, buildEnvironment *php.Array // file is nil for a raw Compose file.
	var text string
	if raw {
		text = d.readRawComposeFile()
		if usesSecrets {
			d.line("Build secrets are configured. Ensure your docker-compose file includes build.secrets configuration for services that need them.")
		}
	} else {
		file = d.parseComposeFile()
		d.addRepositoryEnvironmentFiles(file)
		d.scopeComposeEnvironment(file)
		if usesSecrets {
			d.addComposeBuildSecrets(file)
		}
		buildEnvironment = d.buildtimeVariables()
		d.composeBuildFingerprint = d.buildFingerprint(buildEnvironment)
		addBuildFingerprint(file, d.composeBuildFingerprint)
		text = yaml.Dump(file, yaml.Options{Inline: 10, Indent: 4})
	}
	d.syncPreservedStorageTypes()
	d.generatedCompose = text
	d.writeInHelper(d.workdir+d.composeLocation, text)

	if d.canReuseComposeImages(file) {
		d.skipBuild = true
	} else {
		// A restart keeps the cache on to reuse the images, so set it again for the build.
		d.forceRebuild = d.forceRebuild || d.disableCache
		d.buildComposeImages(file, buildEnvironment)
	}
	d.ensurePreviewImagesHaveNoReservedLabels()

	// After the build: this replaces the build-time .env file with all variables.
	runtime := d.saveRuntimeEnvironment()
	if !raw {
		d.saveComposeEnvironmentFiles(runtime, composeServices(file).StringKeys())
	}
	d.pullComposeImages()
	d.applyComposeStartPins()
	d.checkComposeGate()

	d.startDeployPhase()
	d.stopRunningContainer(true, false)
	d.line("Starting new application.")
	network := app.UUID()
	if d.pullRequest != 0 {
		network += "-" + php.String(int(d.pullRequest))
	}
	if !d.server.swarm() {
		d.run(
			command{text: "docker network inspect '" + network + "' >/dev/null 2>&1 || docker network create --attachable '" + network + "' >/dev/null || true", hidden: true, ignoreErrors: true},
			command{text: remote.NetworkConnectCommand(network), hidden: true, ignoreErrors: true},
		)
	}
	d.startComposeServices()
	d.line("New container started.")
}

func (d *deployment) rawCompose() bool { return d.setting.IsRawComposeDeploymentEnabled }

// writeInHelper replaces a file in the helper container.
func (d *deployment) writeInHelper(path, text string) {
	d.run(
		command{text: "docker exec " + d.uuid + " rm -f " + path, hidden: true},
		command{text: "docker exec -i " + d.uuid + " tee " + path + " > /dev/null", input: &text, hidden: true},
	)
}

// composeServices are the services of a parsed Compose file, empty for a raw one.
func composeServices(file *php.Array) *php.Array {
	if services := file.Array("services"); services != nil {
		return services
	}
	return php.NewArray()
}

// changeSaved runs a step that changes the saved application. The deployment then takes over the changed columns, but
// it keeps its own values of the other ones, which a user can change while it runs.
func (d *deployment) changeSaved(step func(saved *apiwrite.Record) error) {
	read := func() (saved *apiwrite.Record) {
		d.tx(func(u *apiwrite.Unit) (err error) {
			saved, err = applicationOf(u, d.row, false)
			if err == nil && saved == nil {
				err = errors.New("the application does not exist")
			}
			return err
		})
		return saved
	}
	saved := read()
	before := map[string]any{}
	for _, field := range saved.Fields() {
		before[field] = saved.Raw(field)
	}
	d.checkCompose(step(saved))
	for after, i := read(), 0; i < len(after.Fields()); i++ {
		if field := after.Fields()[i]; after.Raw(field) != before[field] {
			d.application.SetComputed(field, after.Raw(field))
		}
	}
}

// parseComposeFile is parseComposeFileForDeployment(). It queues one sync of the file storages with the server, which
// loads the files that come from the repository. A preview has its own copies, so it does not sync them.
func (d *deployment) parseComposeFile() *php.Array {
	var file *php.Array
	var warnings []string
	d.changeSaved(func(saved *apiwrite.Record) error {
		return d.Write.InTx(d.ctx, func(u *apiwrite.Unit) error {
			if _, err := u.Exists("(SELECT 1 FROM applications WHERE id=$1 FOR UPDATE) a", saved.ID()); err != nil {
				return err
			}
			if err := u.Refresh(saved); err != nil {
				return err
			}
			if d.fromPullRequest {
				saved.SetComputed("docker_compose_raw", d.application.Raw("docker_compose_raw"))
			}
			parser, err := composestore.LoadApplication(u, saved)
			if err != nil {
				return err
			}
			parser.State.UsePullRequestCompose = d.fromPullRequest
			options := compose.ApplicationParse{PullRequest: int(d.pullRequest), Commit: d.commit}
			if d.preview != nil {
				options.PreviewID = int(d.preview.ID)
			}
			file, err = parser.Parse(options)
			warnings = parser.State.Warnings
			return err
		})
	})
	if composeServices(file).Len() == 0 {
		throw(failure("The Docker Compose file has no services, or Coolify could not parse it. Check that %s is valid YAML and has a services section.", d.application.Text("docker_compose_location")))
	}
	if d.pullRequest == 0 {
		d.dispatch(handoff.Job{Class: `App\Jobs\ServerFilesFromServerJob`, Args: handoff.Args{"resource": handoff.Model("Application", d.application.ID())}})
	} else {
		warnings = append(warnings, d.sharedNetworkWarnings()...)
	}
	for _, warning := range warnings {
		d.warn("%s", "Warning: "+warning)
	}
	return file
}

func (d *deployment) sharedNetworkWarnings() []string {
	var variables []compose.NamedValue
	d.tx(func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		rows, err := owner.List(true)
		if err != nil {
			return err
		}
		for _, row := range rows {
			value, err := envvars.Value(u, row)
			if err != nil {
				return err
			}
			variable := compose.NamedValue{Name: row.Key}
			if value != nil {
				variable.Value = *value
			}
			variables = append(variables, variable)
		}
		return nil
	})
	return compose.SharedNetworkWarnings(composestore.ParsingVersion(d.application.Text("compose_parsing_version")), d.application.Text("docker_compose_raw"), d.setting.ConnectToDockerNetwork, variables)
}

// readRawComposeFile is oldRawParser(). As in PHP, it makes the directories on the server of the main destination, also
// for an additional server.
func (d *deployment) readRawComposeFile() string {
	text, commands, err := compose.RawDeployment(d.application.Text("docker_compose_raw"), d.application.UUID(), storages.Workdir(d.application))
	d.checkCompose(err)
	// PHP keeps the change for the next save of the application.
	d.check(d.application.Set("docker_compose_raw", text))
	var server int64
	d.tx(func(u *apiwrite.Unit) error {
		table := "standalone_dockers"
		if d.application.Text("destination_type") == `App\Models\SwarmDocker` {
			table = "swarm_dockers"
		}
		return u.Tx.QueryRowContext(u.Ctx, "SELECT server_id FROM "+table+" WHERE id=$1", d.application.Raw("destination_id")).Scan(&server)
	})
	on := d.mainServer
	if server != on.ID {
		if on = d.loadHost(server); on == nil {
			throw(errNoServer)
		}
	}
	d.instantWith(on, remote.Opts{IgnoreErrors: true}, commands...)
	return text
}

// composeProjectName is composeProjectName(). Each preview has its own project, so Docker Compose does not treat the
// containers of the application and of other previews as orphans. Docker Compose names replicas after the project, so
// they use the custom prefix.
func (d *deployment) composeProjectName() string {
	if prefix := phpvalue.OrEmpty(d.setting.CustomContainerNamePrefix); d.replicas() > 1 && !php.Blank(prefix) {
		return prefix
	}
	return withPreviewSuffix(d.application.UUID(), d.pullRequest)
}

// fileStoragePullRequest is previewFileStoragePullRequestId(). The legacy Compose parser mounts the files of the
// application in a preview.
func (d *deployment) fileStoragePullRequest() int64 {
	if d.buildPack == "dockercompose" && d.composeVersion() < 3 {
		return 0
	}
	return d.pullRequest
}

// writeMissingContentFiles is write_missing_content_files(). "" is null.
func (d *deployment) writeMissingContentFiles(composeFile, projectDirectory, envFile string) {
	if d.preserveRepository {
		return
	}
	files := d.storageFiles(d.fileStoragePullRequest(), storages.Deployment{ComposeFile: composeFile, ProjectDirectory: projectDirectory, EnvFile: envFile})
	_, err := files.Ensure(d.ctx, d.fileStorages(), func(message, stream string) {
		d.entry(deployqueue.Entry{Text: message, Error: stream == "stderr"})
	})
	d.check(err)
}
