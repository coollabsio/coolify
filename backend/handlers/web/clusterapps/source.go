package clusterapps

import (
	"errors"
	"net/http"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// GitKind is a kind of Git source, with the form field that has its id.
type GitKind struct{ Value, Label, Description, Field, Empty string }

var gitKinds = []GitKind{
	{"github-app", "GitHub App", "A one-hour installation token for each build", "githubAppId", "No connected GitHub App. Add one in Sources."},
	{"gitlab-app", "GitLab App", "The OAuth token of a GitLab source", "gitlabAppId", "No connected GitLab App. Add one in Sources."},
	{"gitea-app", "Gitea / Forgejo App", "The OAuth token of a Gitea or Forgejo source", "giteaAppId", "No connected Gitea / Forgejo App. Add one in Sources."},
	{"deploy-key", "Deploy key", "A private key of the team, over SSH", "privateKeyId", "No private key. Add one in Keys & Tokens."},
}

func (p *page) gitSource() (inertia.Props, error) {
	w := p.workload
	if !nodebuild.UsesGit(w.SourceType) {
		return nil, webauth.NotFound
	}
	if nodepreview.IsPreview(w) { // The repository is a setting of the application.
		ref := w.GitBranch
		if phpvalue.OrEmpty(w.PullRequestRef) != "" {
			ref = w.PullRequestRef
		}
		return inertia.P("parent", inertia.P("isPreview", true, "repository", w.GitRepository, "ref", ref)), nil
	}
	if p.stack != nil { // The repository is a setting of the stack.
		return inertia.P("parent", inertia.P("isPreview", false, "repository", w.GitRepository, "ref", w.GitBranch)), nil
	}
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	current, used := nodebuild.SourceOf(w), "public"
	ids := []*int64{current.GithubApp, current.GitlabApp, current.GiteaApp, current.PrivateKey}
	form := inertia.P("gitRepository", phpvalue.OrEmpty(w.GitRepository), "gitBranch", phpvalue.OrEmpty(w.GitBranch), "gitCommitSha", phpvalue.OrEmpty(w.GitCommitSha),
		"gitSshKnownHosts", phpvalue.OrEmpty(w.GitSSHKnownHosts))
	kinds := []inertia.Props{}
	for i, kind := range gitKinds {
		if ids[i] != nil && used == "public" {
			used = kind.Value
		}
		form = form.With(kind.Field, ids[i])
		options, err := nodebuild.SourceOptions(p.unit.Ctx, w.TeamID, kind.Value, ids[i], !p.access.Allows("write", "", "", ""))
		if err != nil {
			return nil, err
		}
		list := []inertia.Props{}
		for _, option := range options {
			list = append(list, inertia.P("value", option.ID, "label", option.Name))
		}
		kinds = append(kinds, inertia.P("value", kind.Value, "label", kind.Label, "description", kind.Description, "field", kind.Field, "options", list, "emptyText", kind.Empty))
	}
	repository, commits := nodebuild.WebURL(phpvalue.OrEmpty(w.GitRepository)), ""
	if branch := phpvalue.OrEmpty(w.GitBranch); repository != "" && branch != "" {
		path := branch
		if directory := strings.Trim(phpvalue.OrEmpty(w.BaseDirectory), "/"); directory != "" {
			path += "/" + directory
		}
		commits = repository + "/commits/" + branch
		switch {
		case w.GiteaAppID != nil:
			repository, commits = repository+"/src/branch/"+path, repository+"/commits/branch/"+branch
		case strings.Contains(repository, "bitbucket"):
			repository += "/src/" + path
		default:
			repository += "/tree/" + path
		}
	}
	return inertia.P("parent", nil, "canUpdate", update, "form", form.With("sourceKind", used),
		"links", inertia.P("repository", phpvalue.OrNil(repository), "commits", phpvalue.OrNil(commits)), "kinds", kinds,
		"url", p.link("project.cluster-application.git-source.save")), nil
}

var gitFormFields = map[string]string{"git_repository": "gitRepository", "git_branch": "gitBranch", "git_commit_sha": "gitCommitSha", "git_ssh_known_hosts": "gitSshKnownHosts"}

// SaveGitSource saves the Git Source page. It reads the repository, so it runs outside of a transaction.
func SaveGitSource(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	rules := []apiwrite.FieldRules{apiwrite.F("gitRepository", "nullable", "string"), apiwrite.F("gitBranch", "nullable", "string"),
		apiwrite.F("gitCommitSha", "nullable", "string"), apiwrite.F("gitSshKnownHosts", "nullable", "string", "max:20000"), apiwrite.F("sourceKind", "required", "string")}
	for _, kind := range gitKinds {
		rules = append(rules, apiwrite.F(kind.Field, "nullable", "integer"))
	}
	var loaded *page
	var acting *apiwrite.Service
	wanted := nodebuild.GitSource{Repository: in.Text("gitRepository"), Branch: in.Text("gitBranch"), Commit: in.Text("gitCommitSha"),
		HostKeys: in.Text("gitSshKnownHosts")}
	_, err := within(c, c.Params["workload_uuid"], func(p *page) (*webauth.Response, error) {
		if !p.owns(c.Params) || !nodepreview.CanHavePreviews(p.workload) {
			return nil, webauth.Missing("NodeWorkload")
		}
		loaded, acting = p, (&apiwrite.Call{Unit: p.unit}).Acting()
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if errs := in.Validate(nil, rules...); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		selected := in.Text("sourceKind")
		if selected == "public" {
			return nil, nil
		}
		for _, kind := range gitKinds {
			if kind.Value != selected {
				continue
			}
			if in.Text(kind.Field) == "" {
				return nil, webauth.Fail(kind.Field, "Choose a source.")
			}
			source, _, found, err := nodebuild.FindSource(p.unit.Ctx, p.workload.TeamID, kind.Value, "id", apiwrite.Int(in.Get(kind.Field)))
			if err == nil && !found {
				err = webauth.Fail(kind.Field, "The "+kind.Label+" is not available to the team of this application.")
			}
			wanted.Source = source
			return nil, err
		}
		return nil, webauth.Fail("sourceKind", "Choose a source.")
	})
	if err != nil {
		return nil, err
	}
	err = nodebuild.SaveGitSource(c, acting, loaded.workload, wanted, loaded.access.Allows("write", "", "", ""))
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		if refusal.Denied {
			return nil, &webauth.Abort{Status: http.StatusForbidden, Message: refusal.Message}
		}
		return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
	}
	if err != nil {
		return nil, mappedErrors(err, gitFormFields, "gitRepository")
	}
	return resources.Toasts(c, inertia.P(), resources.Toast{Type: "success", Title: "Success", Text: "Git source saved. Deploy to build it."})
}

var buildFormFields = map[string]string{"build_pack": "buildPack", "base_directory": "baseDirectory", "dockerfile_location": "dockerfileLocation",
	"publish_directory": "publishDirectory", "dockerfile": "dockerfile", "docker_registry_image_name": "dockerRegistryImageName",
	"docker_registry_image_tag": "dockerRegistryImageTag", "registry_credential_uuid": "registryCredentialUuid", "start_command": "startCommand"}

// buildConfiguration has the form fields of an application that Coolify builds.
func (p *page) buildConfiguration() (inertia.Props, error) {
	stored, err := nodebuild.ReadSettings(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	if !sensitive {
		stored.Dockerfile, stored.StartCommand = "", ""
	}
	return inertia.P("registryCredentialUuid", stored.RegistryCredentialUUID, "dockerRegistryImageName", stored.PushImage, "dockerRegistryImageTag", stored.PushTag,
		"baseDirectory", "/"+strings.TrimLeft(stored.BaseDirectory, "/"), "dockerfileLocation", stored.DockerfileLocation, "publishDirectory", stored.PublishDirectory,
		"dockerfile", stored.Dockerfile, "buildPack", stored.BuildPack, "startCommand", stored.StartCommand), nil
}

func (p *page) saveBuildConfiguration() error {
	in := p.Form()
	wanted := nodebuild.Settings{BuildPack: in.Text("buildPack"), BaseDirectory: in.Text("baseDirectory"), DockerfileLocation: in.Text("dockerfileLocation"),
		PublishDirectory: in.Text("publishDirectory"), Dockerfile: in.Text("dockerfile"), PushImage: in.Text("dockerRegistryImageName"),
		PushTag: in.Text("dockerRegistryImageTag"), RegistryCredentialUUID: in.Text("registryCredentialUuid"), StartCommand: in.Text("startCommand")}
	sensitive, err := p.may(clusternode.ReadSensitive)
	if err != nil {
		return err
	}
	if !sensitive { // The form showed these fields empty, so an empty value is no change.
		stored, err := nodebuild.ReadSettings(p.unit, p.workload)
		if err != nil {
			return err
		}
		if wanted.Dockerfile == "" {
			wanted.Dockerfile = stored.Dockerfile
		}
		if wanted.StartCommand == "" {
			wanted.StartCommand = stored.StartCommand
		}
	}
	if err := nodebuild.SaveSettings(p.unit, p.workload.ID, wanted, p.access.Allows("write", "", "", "")); err != nil {
		return mappedErrors(err, buildFormFields, "baseDirectory")
	}
	return p.reload()
}

func (p *page) reload() error {
	updated, err := models.First[models.NodeWorkload](p.unit.Ctx, "", "id=$1", p.workload.ID)
	if updated != nil {
		p.workload = updated
	}
	return err
}
