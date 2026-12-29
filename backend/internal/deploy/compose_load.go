package deploy

import (
	"context"
	"errors"
	"html"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/loadcompose"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// loadComposeFile is loadComposeFileForDeployment().
func (d *deployment) loadComposeFile() {
	branch := d.application.Text("git_branch")
	if d.pullRequest == 0 {
		source := d.readComposeFromCheckout("branch: " + branch)
		d.changeSaved(func(saved *apiwrite.Record) error { return loadcompose.Store(d.ctx, d.Write, saved, source) })
		return
	}
	if d.usesPullRequestCompose() {
		number := php.String(int(d.pullRequest))
		// The columns stay clean, so a save keeps the file of the base branch.
		d.application.SetComputed("docker_compose_raw", d.readComposeFromCheckout("pull request #"+number))
		d.fromPullRequest = true
		d.line("%s", "Using the Docker Compose file at "+d.composeDisplayPath()+" of pull request #"+number+".")
		return
	}
	reason := "Coolify does not know that the branch of the pull request is in this repository. A pull request from a fork could add host mounts to it"
	if d.rawCompose() {
		reason = "raw Compose deployments are on"
	} else if d.publicPreviews() {
		reason = "public PR deployments are on, and a pull request from a fork could add host mounts to it"
	}
	d.line("%s", "This preview uses the Docker Compose file of the "+branch+" branch, because "+reason+".")
	d.changeSaved(func(saved *apiwrite.Record) error {
		err := loadcompose.Load(d.ctx, &loadcompose.Deps{
			DB: d.DB, Remote: d.Remote, HTTP: d.HTTP, Write: d.Write, Cache: d.Cache(),
			Credentials: d.gitCredentials(),
		}, saved.ID())
		if refused := (*loadcompose.Refused)(nil); errors.As(err, &refused) {
			// The message has the HTML escapes of error toasts, but the log escapes HTML itself.
			text := html.UnescapeString(refused.Message)
			d.stopCompose(strings.ToLower(text[:1])+text[1:], failure("%s", refused.Message))
		}
		return err
	})
	if d.previewMayComeFromFork() {
		d.ensureComposeReadsNoServiceFiles()
	}
}

// loadedCompose is loadedComposeFile(): the file for the checks of a preview that can come from a fork, as Docker Compose
// reads it. A file that Coolify cannot read stops the deployment, because the checks would find nothing in it.
func (d *deployment) loadedCompose() *php.Array {
	parsed, err := compose.ParseWithoutTags(d.application.Text("docker_compose_raw"))
	if err != nil {
		d.stopCompose("Coolify cannot read the Docker Compose file, so it cannot check the files that a pull request from a fork supplies. "+err.Error(), nil)
	}
	document, _ := parsed.(*php.Array)
	if document == nil {
		d.stopCompose("the Docker Compose file has no content that Coolify can check. A pull request that can come from a fork needs this check.", nil)
	}
	if part, unreadable := loadcompose.UnreadablePart(document); unreadable {
		d.stopCompose("the Docker Compose file has \""+part+"\", which Coolify cannot check. A pull request that can come from a fork needs this check. Write the key as plain text.", nil)
	}
	return document
}

// ensureComposeReadsNoServiceFiles is ensureComposeFileReadsNoServiceFilesFromPullRequest(). Docker Compose reads the
// extends.file and the label_file of a service from the checkout, so a fork could set the privileges, mounts or labels.
func (d *deployment) ensureComposeReadsNoServiceFiles() {
	services := composeServices(d.loadedCompose())
	for _, name := range services.Keys() {
		service := services.Array(name)
		if service == nil {
			continue
		}
		key := ""
		if extends := service.Array("extends"); extends != nil && !php.Blank(extends.Get("file")) {
			key = "extends.file"
		} else if !php.Blank(service.Get("label_file")) {
			key = "label_file"
		}
		if key != "" {
			d.stopCompose("the service "+php.String(name)+" in the Docker Compose file of the "+d.application.Text("git_branch")+" branch uses "+key+". Docker Compose would read that file from the pull request, which can come from a fork. Define the service and its labels in the Docker Compose file itself.", nil)
		}
	}
}

// ensureComposeCommandsReadOnlyCoolifyFiles is ensureCustomComposeCommandsReadOnlyCoolifyFiles(). The custom commands
// run in the checkout, so a fork could supply the Compose file or the .env file that they read.
func (d *deployment) ensureComposeCommandsReadOnlyCoolifyFiles() {
	for _, setting := range [][2]string{
		{"Custom Build Command", d.application.Text("docker_compose_custom_build_command")},
		{"Custom Start Command", d.application.Text("docker_compose_custom_start_command")},
	} {
		if !php.Blank(setting[1]) && !readsOnlyInjectedFiles(setting[1]) {
			d.stopCompose("the "+setting[0]+" is not one docker compose command without -f, --file, --env-file, or --project-directory. It would read files from the pull request, which can come from a fork. Clear the command, or turn off public PR deployments.", nil)
		}
	}
}

var (
	commandSpace  = regexp.MustCompile(`[\s\v]+`)
	readsFileFlag = regexp.MustCompile(`^(?:-[^-]*f|--(?:file|env-file|project-directory)(?:=|$))`)
)

// readsOnlyInjectedFiles is dockerComposeCommandReadsOnlyInjectedFiles().
func readsOnlyInjectedFiles(command string) bool {
	words := commandSpace.Split(phpvalue.Trim(strings.NewReplacer(`"`, " ", "'", " ").Replace(command)), -1)
	if len(words) < 2 || words[0] != "docker" || words[1] != "compose" || strings.Contains(command, "&&") || strings.Contains(command, "||") {
		return false
	}
	return !slices.ContainsFunc(words, readsFileFlag.MatchString)
}

func (d *deployment) sameRepository() bool {
	return d.preview != nil && d.preview.IsSameRepository
}

// previewMayComeFromFork is previewMayComeFromFork().
func (d *deployment) previewMayComeFromFork() bool { return d.pullRequest != 0 && !d.sameRepository() }

// publicPreviews is hasPublicPrDeployments().
func (d *deployment) publicPreviews() bool {
	return d.setting.IsPreviewDeploymentsEnabled && d.setting.IsPrDeploymentsPublicEnabled
}

// usesPullRequestCompose is usesPullRequestComposeFile(). A branch of the repository itself is as trusted as the base
// branch, but a fork could add host mounts or privileged services.
func (d *deployment) usesPullRequestCompose() bool {
	return d.pullRequest != 0 && d.sameRepository() && !d.publicPreviews() && !d.rawCompose()
}

func (d *deployment) composeDisplayPath() string {
	return strings.TrimRight(d.application.Text("base_directory"), "/") + d.composeLocation
}

// readComposeFromCheckout is readComposeFileFromCheckout(). It must run before cleanupGit.
func (d *deployment) readComposeFromCheckout(source string) string {
	const key = "checkout_compose_file"
	place := d.composeDisplayPath()
	d.run(command{text: d.inHelper(readComposeCommand(d.workdir+d.composeLocation, d.basedir)), hidden: true, save: key})
	text := d.savedText(key)
	stop := func(problem string) {
		d.stopCompose("the Docker Compose file at "+place+" ("+source+") "+problem, nil)
	}
	switch text {
	case "":
		stop("is empty. Check that the file in the repository has content and that your changes are committed and pushed.")
	case "__COOLIFY_COMPOSE_NOT_FOUND__":
		stop("does not exist. Check if you used the right extension (.yaml or .yml) in the compose file name.")
	case "__COOLIFY_COMPOSE_SYMLINK__":
		stop("is a symbolic link. Coolify reads only regular files from the repository. Commit the file itself instead of a link to it.")
	case "__COOLIFY_COMPOSE_TOO_LARGE__":
		stop("exceeds the 5 MiB size limit.")
	}
	if loadcompose.HasIncludes(text) {
		run := func(ctx context.Context, ignoreErrors bool, commands ...string) (string, error) {
			for i, command := range commands {
				commands[i] = d.inHelper(command)
			}
			output, err := d.Remote.Run(ctx, d.server.Server, commands, remote.Opts{IgnoreErrors: ignoreErrors})
			return output.Text, err
		}
		merged, err := loadcompose.Flatten(d.ctx, run, d.basedir, "/tmp/"+d.uuid+"-compose-include", strings.TrimLeft(place, "/"), strings.Trim(d.application.Text("base_directory"), "/"))
		if refused := (*loadcompose.Refused)(nil); errors.As(err, &refused) {
			stop("has an include that Coolify cannot use, so Coolify did not load it. " + refused.Message)
		}
		d.check(err)
		text = merged
	}
	if err := compose.Validate(text); err != nil {
		stop("is not safe to use, so Coolify did not load it. " + err.Error())
	}
	err := d.Write.InTx(d.ctx, func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		return owner.AuthorizeComposeReferences(d.application.Text("docker_compose_raw"), text, envvars.DenyWithoutUser)
	})
	if invalid := (*apiwrite.ValidationError)(nil); errors.As(err, &invalid) {
		stop("was not loaded. " + invalid.Message)
	}
	d.check(err)
	return text
}

// readComposeCommand is checkoutComposeFileReadCommand().
func readComposeCommand(path, repository string) string {
	return "file=" + remote.Quote(path) + "; root=" + remote.Quote(strings.TrimRight(repository, "/")) + `; if [ -L "$file" ]; then echo __COOLIFY_COMPOSE_SYMLINK__; ` +
		`elif [ ! -f "$file" ]; then echo __COOLIFY_COMPOSE_NOT_FOUND__; else case "$(realpath "$file")" in ` +
		`"$root"/*) if [ "$(stat -c %s "$file")" -gt 5242880 ]; then echo __COOLIFY_COMPOSE_TOO_LARGE__; else cat "$file"; fi ;; ` +
		`*) echo __COOLIFY_COMPOSE_SYMLINK__ ;; esac; fi`
}

// stopCompose is stopComposeDeployment().
func (d *deployment) stopCompose(reason string, previous *exception) {
	message := "Deployment stopped: " + reason
	d.warn("%s", message)
	thrown := loggedFailure(message)
	thrown.previous = previous
	throw(thrown)
}
