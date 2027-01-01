package nodebuild

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitclone"
	"app/internal/inertia"
	"app/internal/workload"
	"app/models"
)

const needsTeam = "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."

// Settings are the build settings of an application, with the text of the start command.
type Settings struct {
	BuildPack, BaseDirectory, DockerfileLocation, PublishDirectory string // For a Git source.
	Dockerfile                                                     string // For Inline.
	PushImage, PushTag                                             string // Each build also goes to this image.
	RegistryCredentialUUID                                         string
	StartCommand                                                   string
}

// ReadSettings gives the stored settings. They can contain secrets: show Dockerfile and StartCommand only with the level ReadSensitive.
func ReadSettings(u *apiwrite.Unit, w *models.NodeWorkload) (Settings, error) {
	stored, err := workload.ReadConfiguration(u, w.ID)
	if err != nil {
		return Settings{}, err
	}
	credential, err := workload.RegistryCredentialUUID(u, w)
	return Settings{BuildPack: w.SourceType, BaseDirectory: text(w.BaseDirectory), DockerfileLocation: text(w.DockerfileLocation),
		PublishDirectory: text(w.PublishDirectory), Dockerfile: text(w.Dockerfile), PushImage: text(w.DockerRegistryImageName),
		PushTag: text(w.DockerRegistryImageTag), RegistryCredentialUUID: credential, StartCommand: workload.JoinCommand(stored.Command)}, err
}

// DeploymentSettings are the webhook deployment settings of an application.
type DeploymentSettings struct {
	AutoDeploy, CancelQueued, CancelBuilding bool
}

// SaveDeploymentSettings stores the webhook deployment settings. Stopping a building deployment also cancels queued ones.
func SaveDeploymentSettings(u *apiwrite.Unit, w *models.NodeWorkload, settings DeploymentSettings) error {
	return models.Update(u.Ctx, w, apiwrite.M(
		"is_auto_deploy_enabled", settings.AutoDeploy,
		"is_auto_cancel_queued_deployments_enabled", settings.CancelQueued || settings.CancelBuilding,
		"is_auto_cancel_building_deployments_enabled", settings.CancelBuilding,
	))
}

// BuildPacks are the ways to build a Git repository, as options of a form.
func BuildPacks() []inertia.Props {
	return []inertia.Props{inertia.P("value", Railpack, "label", "Railpack"), inertia.P("value", Static, "label", "Static"),
		inertia.P("value", Dockerfile, "label", "Dockerfile")}
}

// PathRules are the rules for a path in the repository.
var PathRules = []any{"nullable", "string", "max:512", `regex:/^\/?[A-Za-z0-9._\/-]*$/`, `not_regex:/(^|\/)\.\.(\/|$)/`}

func directory(value string) any {
	if value = strings.Trim(value, " /"); value == "." {
		value = ""
	}
	return optional(value)
}

func filePath(value string) any { return optional(strings.TrimLeft(strings.TrimSpace(value), "/")) }

// SaveSettings stores the settings for the next build. allowTeamCredentials is the team-wide Write level of the user, which a new
// registry credential needs.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Write. Errors for the
// user are a *workload.Refusal or a *workload.Invalid with the names of the REST API.
func SaveSettings(u *apiwrite.Unit, id int64, wanted Settings, allowTeamCredentials bool) error {
	w, err := lockSource(u, id)
	if err != nil {
		return err
	}
	fields := apiwrite.M("base_directory", wanted.BaseDirectory, "dockerfile_location", wanted.DockerfileLocation, "publish_directory", wanted.PublishDirectory,
		"docker_registry_image_name", wanted.PushImage, "docker_registry_image_tag", wanted.PushTag, "start_command", wanted.StartCommand,
		"build_pack", wanted.BuildPack, "dockerfile", wanted.Dockerfile)
	rules := []apiwrite.FieldRules{
		apiwrite.F("docker_registry_image_name", append(apiwrite.RulesOf("dockerImageNameRules()"), "not_regex:/@/", `not_regex:/^localhost\//`)...),
		apiwrite.F("docker_registry_image_tag", "nullable", "string", "max:128", `regex:/^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$/`),
		apiwrite.F("start_command", "nullable", "string", "max:16384"),
	}
	git := UsesGit(w.SourceType)
	if git {
		rules = append(rules, apiwrite.F("build_pack", "required", "in:railpack,static,dockerfile"), apiwrite.F("base_directory", PathRules...),
			apiwrite.F("dockerfile_location", PathRules...), apiwrite.F("publish_directory", PathRules...))
	}
	errs := (apiwrite.Input{Map: fields}).Validate(map[string]string{
		"docker_registry_image_name.regex":     "Enter an image repository without a tag, for example ghcr.io/acme/api.",
		"docker_registry_image_name.not_regex": "Enter an image repository in a registry, without a digest.",
	}, rules...)
	if !git && !validDockerfile(wanted.Dockerfile) {
		errs.Add("dockerfile", wrongDockerfile)
	}
	command, err := workload.SplitCommand(wanted.StartCommand)
	if err != nil {
		errs.Add("start_command", err.Error())
	}
	image := strings.TrimSpace(wanted.PushImage)
	if image == "" && wanted.RegistryCredentialUUID != "" {
		errs.Add("registry_credential_uuid", "Set the Docker image name to push with a registry credential.")
	}
	if errs.Any() {
		return &workload.Invalid{Errors: errs}
	}
	credential, err := workload.RegistryCredentialForImage(u, w.TeamID, wanted.RegistryCredentialUUID, image)
	if err != nil {
		return err
	}
	var credentialID *int64
	if credential != nil {
		credentialID = &credential.ID
		// A login covers all images of its registry, so another image is a new use of it.
		same := w.RegistryCredentialID != nil && *w.RegistryCredentialID == credential.ID && text(w.DockerRegistryImageName) == image
		if !same && !allowTeamCredentials {
			return &workload.Refusal{Message: needsTeam, Denied: true}
		}
	}
	changes := apiwrite.M("registry_credential_id", credentialID, "docker_registry_image_name", optional(image),
		"docker_registry_image_tag", optional(strings.TrimSpace(wanted.PushTag)))
	if git {
		changes.Set("source_type", wanted.BuildPack)
		changes.Set("base_directory", directory(wanted.BaseDirectory))
		changes.Set("dockerfile_location", filePath(wanted.DockerfileLocation))
		changes.Set("publish_directory", directory(wanted.PublishDirectory))
	} else {
		changes.Set("dockerfile", wanted.Dockerfile)
	}
	if err := models.Update(u.Ctx, w, changes); err != nil {
		return err
	}
	return workload.SaveCommand(u, w, command)
}

func lockSource(u *apiwrite.Unit, id int64) (*models.NodeWorkload, error) {
	w, err := models.Lock[models.NodeWorkload](u.Ctx, id)
	switch {
	case err != nil:
		return nil, err
	case w == nil || w.DesiredState == "removed":
		return nil, refuse("The application no longer exists.")
	case !Builds(w):
		return nil, refuse("This application runs a Docker image. It has no Git or Dockerfile settings.")
	}
	return w, nil
}

// GitSource is where an application gets its code. An empty Commit builds the newest commit of the branch.
type GitSource struct {
	Repository, Branch, Commit string
	HostKeys                   string // Lines of known_hosts. Without a line for the host, Coolify trusts the first key.
	Source                     Source
}

var fullCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// SaveGitSource stores another repository, branch, commit or Git source. It reads the branch first, so a missing access shows now and
// not in the next build. Call it without an open transaction.
//
// allowTeamCredentials is the team-wide Write level of the user. The caller loads the workload with the team of the user and checks
// clusternode.AllowsWorkload with the level Write. Errors for the user are a *workload.Refusal or a *workload.Invalid.
func SaveGitSource(ctx context.Context, s *apiwrite.Service, w *models.NodeWorkload, wanted GitSource, allowTeamCredentials bool) error {
	if !UsesGit(w.SourceType) {
		return refuse("This application has no Git repository.")
	}
	wanted.Repository, wanted.Branch = strings.TrimSpace(wanted.Repository), strings.TrimSpace(wanted.Branch)
	wanted.Commit = strings.ToLower(strings.TrimSpace(wanted.Commit))
	errs := (apiwrite.Input{Map: apiwrite.M("git_repository", wanted.Repository, "git_branch", wanted.Branch)}).Validate(nil,
		apiwrite.F("git_repository", "required", "string", "max:2048", apiwrite.GitRepositoryURL(false)),
		apiwrite.F("git_branch", "required", "string", "max:255", apiwrite.RuleFunc(apiwrite.GitBranch)))
	if wanted.Commit != "" && !fullCommit.MatchString(wanted.Commit) {
		errs.Add("git_commit_sha", "Enter the full commit SHA (40 or 64 hexadecimal characters), or leave it empty to build the latest commit of the branch.")
	}
	CheckHostKeys(errs, wanted.HostKeys)
	if errs.Any() {
		return &workload.Invalid{Errors: errs}
	}
	// A token opens every repository of its source, so another repository is a new use of it.
	if wanted.Source != (Source{}) && !allowTeamCredentials && (wanted.Repository != text(w.GitRepository) || !sameSource(wanted.Source, SourceOf(w))) {
		return &workload.Refusal{Message: needsTeam, Denied: true}
	}
	hosts, err := reachable(ctx, s, w.TeamID, wanted)
	if err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			errs.Add("git_repository", refusal.Message)
			return &workload.Invalid{Errors: errs}
		}
		return err
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := lockSource(u, w.ID)
		if err != nil {
			return err
		}
		if text(current.GitRepository) != wanted.Repository { // The pull requests belong to the old repository.
			previews, err := models.List[models.NodeWorkload](u.Ctx, "id", "preview_of_id=$1 AND desired_state<>'removed'", current.ID)
			if err != nil {
				return err
			}
			for _, preview := range previews {
				if err := RemovePreview(u, preview, nil); err != nil {
					return err
				}
			}
		}
		return models.Update(u.Ctx, current, apiwrite.M("git_repository", wanted.Repository, "git_branch", wanted.Branch, "git_commit_sha", optional(wanted.Commit),
			"git_ssh_known_hosts", optional(strings.Join(hosts, "\n")),
			"github_app_id", wanted.Source.GithubApp, "gitlab_app_id", wanted.Source.GitlabApp, "gitea_app_id", wanted.Source.GiteaApp, "private_key_id", wanted.Source.PrivateKey))
	})
}

// CheckHostKeys refuses a line of known_hosts that is not valid, as an error of the field git_ssh_known_hosts.
func CheckHostKeys(errs *apiwrite.Errors, keys string) {
	for _, line := range strings.FieldsFunc(keys, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if line = strings.TrimSpace(line); line != "" && len(gitclone.SavedHostKeys(line)) == 0 {
			errs.Add("git_ssh_known_hosts", "Each line needs a host, a key type and a key, like git.example.com ssh-ed25519 AAAA... Coolify reads the keys of GitHub and Bitbucket Cloud itself.")
			return
		}
	}
}

// reachable checks that the source opens the repository and that the branch exists. It returns the SSH host keys to save.
func reachable(ctx context.Context, s *apiwrite.Service, team int64, source GitSource) ([]string, error) {
	saved := gitclone.SavedHostKeys(source.HostKeys)
	login, err := credentialFor(ctx, s, team, source.Source, source.Repository)
	if err != nil {
		return nil, err
	}
	if login.hosts != nil {
		login.hosts.saved = saved
	}
	if _, err = resolveCommit(ctx, s.HTTP, source.Repository, source.Branch, login); err != nil || login.hosts == nil {
		return saved, err
	}
	return login.hosts.saved, nil
}

func sameSource(a, b Source) bool {
	same := func(x, y *int64) bool { return x == y || x != nil && y != nil && *x == *y }
	return same(a.GithubApp, b.GithubApp) && same(a.GitlabApp, b.GitlabApp) && same(a.GiteaApp, b.GiteaApp) && same(a.PrivateKey, b.PrivateKey)
}

// FindSource finds a Git source of the team, or a system-wide one, by one column: "id" or "uuid". kind is "github-app", "gitlab-app",
// "gitea-app" or "deploy-key". page is the address of the source, below which its repositories are. found is false for an unknown one.
func FindSource(ctx context.Context, team int64, kind, column string, value any) (source Source, page string, found bool, err error) {
	if column != "id" && column != "uuid" {
		return source, "", false, nil
	}
	usable := column + "=$1 AND (team_id=$2 OR is_system_wide) AND NOT is_public"
	switch kind {
	case "github-app":
		app, err := models.First[models.GithubApp](ctx, "", usable, value, team)
		if err != nil || app == nil {
			return source, "", false, err
		}
		return Source{GithubApp: &app.ID}, app.HTMLURL, true, nil
	case "gitlab-app":
		app, err := models.First[models.GitlabApp](ctx, "", usable, value, team)
		if err != nil || app == nil {
			return source, "", false, err
		}
		return Source{GitlabApp: &app.ID}, app.HTMLURL, true, nil
	case "gitea-app":
		app, err := models.First[models.GiteaApp](ctx, "", usable, value, team)
		if err != nil || app == nil {
			return source, "", false, err
		}
		return Source{GiteaApp: &app.ID}, app.HTMLURL, true, nil
	case "deploy-key":
		key, err := deployKey(ctx, team, column, value)
		if err != nil || key == nil {
			return source, "", false, err
		}
		return Source{PrivateKey: &key.ID}, "", true, nil
	}
	return source, "", false, nil
}

// notCoolifyKey leaves out the keys that open the server of Coolify, because a build sends its key to a builder.
const notCoolifyKey = `id<>0 AND NOT EXISTS (SELECT 1 FROM servers WHERE servers.private_key_id=private_keys.id AND (servers.id=0 OR servers.ip='host.docker.internal'))`

// deployKey finds a key of the team that a build can use, by "id" or "uuid". It is nil without one.
func deployKey(ctx context.Context, team int64, column string, value any) (*models.PrivateKey, error) {
	condition := column + "=$2"
	if os.Getenv("APP_ENV") != "local" {
		condition += " AND " + notCoolifyKey
	}
	return models.FirstOwned[models.PrivateKey](ctx, team, "", condition, value)
}

// SourceOption is a Git source that the user can select.
type SourceOption struct {
	ID      int64  `db:"id"`
	Name    string `db:"name"`
	HTMLURL string `db:"html_url"`
}

var sourceQueries = map[string]string{
	"github-app": `SELECT id, name, html_url FROM github_apps WHERE (team_id=$1 OR is_system_wide) AND NOT is_public AND app_id IS NOT NULL AND installation_id IS NOT NULL AND private_key_id IS NOT NULL`,
	"gitlab-app": `SELECT id, name, html_url FROM gitlab_apps WHERE (team_id=$1 OR is_system_wide) AND NOT is_public AND access_token IS NOT NULL`,
	"gitea-app":  `SELECT id, name, html_url FROM gitea_apps WHERE (team_id=$1 OR is_system_wide) AND NOT is_public AND access_token IS NOT NULL`,
	"deploy-key": `SELECT id, name, '' AS html_url FROM private_keys WHERE team_id=$1 AND ` + notCoolifyKey,
}

// SourceOptions lists the sources of a kind that a build can use. A token source needs an https:// address, but the current one stays
// in the list. onlyCurrent hides the others, for a user who may not use team credentials.
func SourceOptions(ctx context.Context, team int64, kind string, current *int64, onlyCurrent bool) ([]SourceOption, error) {
	rows, err := models.Select[SourceOption](ctx, sourceQueries[kind]+" ORDER BY name", team)
	if err != nil {
		return nil, err
	}
	out := []SourceOption{}
	for _, row := range rows {
		used := current != nil && *current == row.ID
		if used || !onlyCurrent && (kind == "deploy-key" || strings.HasPrefix(row.HTMLURL, "https://")) {
			out = append(out, *row)
		}
	}
	return out, nil
}
