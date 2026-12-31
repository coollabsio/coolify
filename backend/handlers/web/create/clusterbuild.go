package create

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/newresource"
	"app/internal/nodebuild"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/webauth"
	"app/internal/workload"
)

// clusterBuilds are the types that a cluster builds.
var clusterBuilds = []string{"public", "private-gh-app", "private-gitlab-app", "private-gitea-app", "private-deploy-key", "dockerfile"}

const (
	composeBuild    = "dockercompose"
	composeLocation = "/docker-compose.yaml"
)

// clusterSource is the Git App of a form.
type clusterSource struct{ provider, kind, label string }

var clusterSources = map[string]clusterSource{
	"private-gh-app":     {"github", "github-app", "GitHub App"},
	"private-gitlab-app": {"gitlab", "gitlab-app", "GitLab App"},
	"private-gitea-app":  {"gitea", "gitea-app", "Gitea / Forgejo App"},
}

// clusterFlow has the values that a form starts with that builds on a cluster.
func clusterFlow(c *webauth.Context, u *apiwrite.Unit, p *places.Place, flow string) (inertia.Props, error) {
	props, err := imageFlow(c, u, p)
	if err != nil {
		return nil, err
	}
	if flow == "dockerfile" {
		return props.With("dockerfile", devOnly(c, devDockerfile)), nil
	}
	props = props.With("defaults", inertia.P("build_pack", nodebuild.Railpack, "base_directory", "/", "dockerfileLocation", "Dockerfile", "publishDirectory", "",
		"composeLocation", composeLocation, "stackPlacement", "one")).
		With("buildPacks", append(nodebuild.BuildPacks(), inertia.P("value", composeBuild, "label", "Docker Compose"))).With("composeBuildPack", composeBuild)
	if flow == "private-deploy-key" {
		keys, err := deployKeyOptions(c, u)
		if err != nil {
			return nil, err
		}
		usable, err := nodebuild.SourceOptions(u.Ctx, p.Team, "deploy-key", nil, false)
		if err != nil {
			return nil, err
		}
		keys = slices.DeleteFunc(keys, func(key inertia.Props) bool {
			return !slices.ContainsFunc(usable, func(option nodebuild.SourceOption) bool { return option.ID == key.Get("id") })
		})
		return props.With("privateKeys", keys).With("privateKeysUrl", c.Path("security.private-key.index")), nil
	}
	source, ok := clusterSources[flow]
	if !ok {
		return props, nil
	}
	// Without access to team credentials the list is empty, and there is no form for a new source.
	sources, onHTTP := []inertia.Props{}, 0
	props = props.With("sourceLabel", source.label).With("sourcesUrl", c.Path("source.all"))
	if err := application.UseTeamCredentials(newresource.Call(c, u)); apiwrite.IsDenied(err) {
		return props.With("sources", sources).With("httpSourceCount", 0), nil
	} else if err != nil {
		return nil, err
	}
	options, err := nodebuild.SourceOptions(u.Ctx, p.Team, source.kind, nil, false)
	if err != nil {
		return nil, err
	}
	for _, option := range options {
		sources = append(sources, inertia.P("id", option.ID, "name", option.Name, "htmlUrl", option.HTMLURL))
	}
	if source.provider != "github" {
		all, err := appSources(c, u, source.provider, "")
		if err != nil {
			return nil, err
		}
		onHTTP = len(all) - len(options)
	}
	form, err := sourceForm(c, source.provider)
	return props.With("sources", sources).With("httpSourceCount", onHTTP).With("createSource", inertia.P("teamId", c.Team.ID, "form", form)), err
}

var clusterSourceRules = []apiwrite.FieldRules{apiwrite.F("flow", "required|string|in:private-gh-app,private-gitlab-app,private-gitea-app"), apiwrite.F("source_id", "required|integer")}

// ClusterRepositories lists the repositories of a Git App for a form that builds on a cluster.
func ClusterRepositories(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	if errs := in.Validate(nil, clusterSourceRules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	b, err := browse(c, clusterSources[in.Text("flow")].provider, apiwrite.Int(in.Get("source_id")))
	if err != nil {
		return nil, err
	}
	list, err := b.repositories(c)
	if err != nil {
		return failedToast(c, webauth.Refusal(err.Error()), nil)
	}
	text := func(item any, path ...string) string { return apiwrite.String(phpvalue.At(item, path...)) }
	out := []inertia.Props{}
	for _, item := range list {
		repository := inertia.P("id", phpvalue.At(item, "id"), "name", text(item, "name"), "default_branch", cmp.Or(text(item, "default_branch"), "main"))
		if b.github != nil {
			repository = repository.With("owner", text(item, "owner", "login")).With("label", cmp.Or(text(item, "full_name"), text(item, "name")))
		} else {
			path := cmp.Or(text(item, "path_with_namespace"), text(item, "full_name"))
			repository = repository.With("path", path).With("label", path)
		}
		out = append(out, repository)
	}
	slices.SortStableFunc(out, func(a, b inertia.Props) int { return strings.Compare(a.Get("label").(string), b.Get("label").(string)) })
	answer := inertia.P("repositories", out)
	if b.github != nil {
		address := ""
		err = c.Write(func(u *apiwrite.Unit) (err error) {
			address, err = installationURL(c, u, b.source)
			return err
		})
		if err != nil {
			return nil, err
		}
		answer = answer.With("accessUrl", address)
	}
	return c.JSON(http.StatusOK, answer)
}

// ClusterBranches lists the branches of a repository for a form that builds on a cluster.
func ClusterBranches(c *webauth.Context) (*webauth.Response, error) {
	in := c.Form()
	rules := append(clusterSourceRules[:2:2], apiwrite.F("repository_id", "required|integer"),
		apiwrite.F("owner", "nullable", "required_if:flow,private-gh-app", "string", "max:255", `regex:/^[a-zA-Z0-9\-_]+$/`),
		apiwrite.F("repository", "nullable", "required_if:flow,private-gh-app", "string", "max:255", `regex:/^[a-zA-Z0-9\-_\.]+$/`),
		apiwrite.F("path", append([]any{"nullable", "required_if:flow,private-gitea-app"}, repositoryPath...)...), apiwrite.F("default_branch", "nullable|string|max:255"))
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	b, err := browse(c, clusterSources[in.Text("flow")].provider, apiwrite.Int(in.Get("source_id")))
	if err != nil {
		return nil, err
	}
	return b.branchList(c, in)
}

var (
	repositoryPath = []any{"string", "max:512", `regex:/^[A-Za-z0-9._-]+(\/[A-Za-z0-9._-]+)+$/`, `not_regex:/(^|\/)\.\.?(\/|$)/`}
	branchRules    = []any{"required", "string", "max:255", apiwrite.RuleFunc(apiwrite.GitBranch)}
)

// StoreClusterApplication creates an application that a cluster builds, or a stack from the Compose file of a repository. It does not deploy. It reads the repository, so it runs
// outside of a transaction.
func StoreClusterApplication(c *webauth.Context) (*webauth.Response, error) {
	f := &applicationForm{c: c, in: c.Form()}
	if errs := f.in.Validate(nil, apiwrite.F("flow", "required|string|in:"+strings.Join(clusterBuilds, ","))); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	flow := f.in.Text("flow")
	source, isApp := clusterSources[flow]
	trimmed := func(field string) string { return strings.TrimSpace(textOf(f.in, field)) }

	// The form of a public repository has other names for two fields.
	pack, base, branch, address := "build_pack", "base_directory", "branch", "repository"
	build := nodebuild.Input{SourceType: nodebuild.Inline, Dockerfile: textOf(f.in, "dockerfile")}
	rules := []apiwrite.FieldRules{apiwrite.F("deploymentTarget", "required", "string", clusterRule), apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false)")...)}
	switch {
	case flow == "dockerfile":
		address = "dockerfile"
		rules = append(rules, apiwrite.F("dockerfile", "required"))
	case flow == "public":
		pack, base = "buildPack", "baseDirectory"
		rules = append(rules, apiwrite.F(address, "required", "string", "max:2048", "starts_with:https://", apiwrite.GitRepositoryURL(false)))
	case flow == "private-deploy-key":
		address = "repository_url"
		rules = append(rules, apiwrite.F(address, "required", "string", "max:2048", apiwrite.GitRepositoryURL(false)))
	case source.provider == "github":
		branch = "selected_branch_name"
		rules = append(rules, apiwrite.F("selected_repository_owner", "required", "string", `regex:/^[a-zA-Z0-9\-_]+$/`),
			apiwrite.F("selected_repository_repo", "required", "string", `regex:/^[a-zA-Z0-9\-_\.]+$/`))
	default:
		branch = "selected_branch_name"
		rules = append(rules, apiwrite.F("selected_repository_path", append([]any{"required"}, repositoryPath...)...))
	}
	if flow != "dockerfile" {
		build = nodebuild.Input{SourceType: textOf(f.in, pack), Repository: trimmed(address), Branch: trimmed(branch), BaseDirectory: textOf(f.in, base),
			DockerfilePath: textOf(f.in, "dockerfileLocation"), PublishDirectory: textOf(f.in, "publishDirectory")}
		rules = append(rules, apiwrite.F(branch, branchRules...), apiwrite.F(pack, "required|in:railpack,static,dockerfile,"+composeBuild), apiwrite.F(base, nodebuild.PathRules...),
			apiwrite.F("dockerfileLocation", nodebuild.PathRules...), apiwrite.F("publishDirectory", nodebuild.PathRules...),
			apiwrite.F("composeLocation", nodebuild.PathRules...), apiwrite.F("stackPlacement", "required|in:one,spread"))
	}
	values := apiwrite.M()
	for _, field := range []string{"deploymentTarget", "name", "dockerfile", "repository", "repository_url", "branch", "selected_repository_owner",
		"selected_repository_repo", "selected_repository_path", "selected_branch_name", pack, base, "dockerfileLocation", "publishDirectory", "composeLocation", "stackPlacement"} {
		values.Set(field, textOf(f.in, field))
	}
	for _, field := range []string{address, branch} {
		if field != "dockerfile" {
			values.Set(field, trimmed(field))
		}
	}
	errs := (apiwrite.Input{Map: values}).Validate(map[string]string{"repository.starts_with": "Use the https:// URL of a public repository."}, rules...)
	if errs.Any() {
		return f.failed(errs, nil)
	}
	input, err := f.clusterInput(textOf(f.in, "deploymentTarget"))
	if err != nil {
		return nil, err
	}
	if isApp || flow == "private-deploy-key" {
		kind, id := cmp.Or(source.kind, "deploy-key"), "source_id"
		if !isApp {
			id = "private_key_id"
		}
		page, err := f.useSource(&build, kind, apiwrite.Int(f.in.Get(id)))
		if err != nil {
			return nil, err
		}
		path := trimmed("selected_repository_path")
		if source.provider == "github" {
			path = trimmed("selected_repository_owner") + "/" + trimmed("selected_repository_repo")
		}
		if isApp {
			build.Repository, address = strings.TrimRight(page, "/")+"/"+path, branch
		} else {
			build.Repository = nodebuild.SSHURL(build.Repository)
		}
	}
	if build.SourceType == composeBuild && flow != "dockerfile" {
		return f.storeStack(input, build, address)
	}
	input.Name = textOf(f.in, "name")
	created, err := nodebuild.Create(c, c.Acting(), clusternode.Link(), input, build)
	return f.onClusterDone(created, err, address, nil)
}

// storeStack creates a stack. Its Compose file stays in the repository.
func (f *applicationForm) storeStack(target workload.Input, build nodebuild.Input, field string) (*webauth.Response, error) {
	created, err := nodestack.CreateFromGit(f.c, f.c.Acting(), nodestack.Input{EnvironmentID: target.EnvironmentID, ClusterID: target.ClusterID, NodeID: target.NodeID,
		Spread: target.NodeID == nil && textOf(f.in, "stackPlacement") == "spread", Name: textOf(f.in, "name"), User: stackUser(f.c, f.place),
		Source: &nodestack.Source{GitSource: nodebuild.GitSource{Repository: build.Repository, Branch: build.Branch, Source: build.Source},
			BaseDirectory: build.BaseDirectory, ComposeLocation: cmp.Or(strings.TrimSpace(textOf(f.in, "composeLocation")), composeLocation)}})
	return f.createdOnCluster(func() string { return stackURL(f.c, f.place, created) }, err, field, nil)
}

// useSource sets the Git source of the team, for a user who can use the credentials of the team. It gives the address of the source.
func (f *applicationForm) useSource(build *nodebuild.Input, kind string, id int64) (page string, err error) {
	err = f.c.Write(func(u *apiwrite.Unit) error {
		if err := application.UseTeamCredentials(newresource.Call(f.c, u)); err != nil {
			return err
		}
		found := false
		build.Source, page, found, err = nodebuild.FindSource(u.Ctx, f.place.Team, kind, "id", id)
		if err == nil && !found {
			err = webauth.NotFound
		}
		return err
	})
	return page, err
}
