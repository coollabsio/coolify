package apiwritelife

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/deployqueue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

const registryDeploymentsLimit = 10

func RollbackImages(c *apiwrite.Call) (*apiwrite.Response, error) {
	app, err := application(c, "view")
	if err != nil {
		return nil, err
	}
	current, images, err := rollbackImages(c.Unit, app.Record)
	if err != nil {
		current, images = nil, []any{}
	}
	return apiwrite.JSON(200, apiwrite.M("current", current, "images", images))
}

func Rollback(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("commit", "required", "string")).Extra(in, "commit"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	app, err := application(c, "deploy")
	if err != nil {
		return nil, err
	}
	commit, err := deployqueue.GitRef(in.Text("commit"), "rollback commit")
	if err != nil {
		return nil, apiwrite.InvalidField("commit", err.Error())
	}
	if allowed, err := allowsRollback(c.Unit, app.Record, commit); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.InvalidField("commit", "The commit is not a rollback image or a successful deployment of this application.")
	}
	result, uuid, err := queue(c, deployqueue.Request{Application: app.Record, Commit: commit, Rollback: true})
	if err != nil {
		return nil, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return apiwrite.Message(400, result.Message)
	case deployqueue.StatusSkipped:
		return apiwrite.Message(200, result.Message)
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Rollback deployment queued.", "deployment_uuid", uuid))
}

// allowsRollback is allowsRollbackTo(). Any other commit, for example one of an
// unmerged pull request, is refused, because a rollback builds a missing image
// from source.
func allowsRollback(u *apiwrite.Unit, app *apiwrite.Record, tag string) (bool, error) {
	deployed, err := u.Exists("application_deployment_queues WHERE application_id=$1 AND status='finished' AND pull_request_id=0 AND NOT rollback AND commit=$2", strconv.FormatInt(app.ID(), 10), tag)
	if err != nil || deployed {
		return deployed, err
	}
	_, images, err := rollbackImages(u, app)
	return slices.ContainsFunc(images, func(image any) bool { return image.(*apiwrite.Map).Get("tag") == tag }), err
}

var previewTag = regexp.MustCompile(`\Apr-[0-9]+(-|\z)`)

// rollbackImages is GetRollbackImages: the images on the server, and those of
// recent deployments in the registry. current is nil or the tag that runs.
func rollbackImages(u *apiwrite.Unit, app *apiwrite.Record) (current any, images []any, err error) {
	images = []any{}
	listed := map[string]bool{}
	add := func(tag string, created any, source string) {
		if !listed[tag] {
			listed[tag] = true
			images = append(images, apiwrite.M("tag", tag, "created_at", created, "is_current", tag == current, "source", source))
		}
	}
	server, err := serverOf(u, app)
	if err != nil {
		return nil, nil, err
	}
	if server != nil && server.Functional() {
		if err := u.Commit(); err != nil {
			return nil, nil, err
		}
		repositories := repositoriesOf(app)
		if current, err = currentTag(u, server, app, repositories); err != nil {
			return nil, nil, err
		}
		out, err := u.Remote.Run(u.Ctx, server.Server.Server, []string{"docker images --format '{{.Repository}}#{{.Tag}}#{{.CreatedAt}}'"}, remote.Opts{})
		if err != nil {
			return nil, nil, err
		}
		for line := range strings.SplitSeq(out.Text, "\n") {
			parts := strings.Split(line, "#")
			// Previews tag their images pr-<id>-... in the same repository. They run code that production never ran.
			if len(parts) < 2 || !slices.Contains(repositories, parts[0]) || apiwrite.Blank(parts[1]) || previewTag.MatchString(parts[1]) {
				continue
			}
			var created any
			if len(parts) > 2 {
				created = parts[2]
			}
			add(parts[1], created, "local")
		}
	}
	// Docker image applications do not push, and Dockerfile applications always push the latest tag.
	if pack := app.Text("build_pack"); apiwrite.Blank(app.Get("docker_registry_image_name")) || pack == "dockerimage" || pack == "dockercompose" || !apiwrite.Blank(app.Get("dockerfile")) {
		return current, images, nil
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT commit,max(updated_at)::text AS deployed_at FROM application_deployment_queues
 WHERE application_id=$1 AND status='finished' AND pull_request_id=0 AND commit IS NOT NULL AND commit<>'HEAD'
 GROUP BY commit ORDER BY deployed_at DESC LIMIT $2`, strconv.FormatInt(app.ID(), 10), registryDeploymentsLimit)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var commit string
		var deployed *string
		if err := rows.Scan(&commit, &deployed); err != nil {
			return nil, nil, err
		}
		var created any
		if deployed != nil {
			created = *deployed
		}
		add(commit[:min(len(commit), 128)], created, "registry")
	}
	return current, images, rows.Err()
}

func repositoriesOf(app *apiwrite.Record) []string {
	if app.Text("build_pack") == "dockercompose" {
		names := compose.ServiceNames(app.Text("docker_compose_raw"))
		for i, name := range names {
			names[i] = app.UUID() + "_" + name
		}
		return names
	}
	if name := app.Text("docker_registry_image_name"); apiwrite.Bool(name) {
		return []string{name}
	}
	return []string{app.UUID()}
}

// currentTag is nil when no container runs, or when the running containers use
// different tags, as during a rolling update.
func currentTag(u *apiwrite.Unit, server *stopping.Server, app *apiwrite.Record, repositories []string) (any, error) {
	containers, err := containersOf(u, server, app, 0)
	if err != nil {
		return nil, err
	}
	tags := []any{}
	for _, container := range containers {
		if container.State != "running" || !slices.ContainsFunc(repositories, func(name string) bool { return strings.HasPrefix(container.Image, name+":") }) {
			continue
		}
		if tag := imageTag(container.Image); !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	if len(tags) != 1 {
		return nil, nil
	}
	return tags[0], nil
}

// imageTag is the tag of an image reference, or nil for a digest.
func imageTag(reference string) any {
	colon := strings.LastIndex(reference, ":")
	if strings.Contains(reference, "@") || colon < 0 || colon < strings.LastIndex(reference, "/") || !apiwrite.Bool(reference[colon+1:]) {
		return nil
	}
	return reference[colon+1:]
}

// serverOf is $application->destination->server. It is nil when it is gone.
func serverOf(u *apiwrite.Unit, app *apiwrite.Record) (*stopping.Server, error) {
	table := "standalone_dockers"
	if app.Text("destination_type") == `App\Models\SwarmDocker` {
		table = "swarm_dockers"
	}
	id := int64(-1)
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT COALESCE((SELECT server_id FROM "+table+" WHERE id=$1),-1)", app.Raw("destination_id")).Scan(&id); err != nil {
		return nil, err
	}
	return stopping.LoadServer(u.Ctx, u.DB, id, false)
}

// containersOf is getCurrentApplicationContainerStatus(). Commit the rows first.
func containersOf(u *apiwrite.Unit, server *stopping.Server, app *apiwrite.Record, pullRequest int64) ([]stopping.Container, error) {
	return stopping.Deps{Env: &serverstate.Env{Remote: u.Remote}}.ApplicationContainers(u.Ctx, server, app.UUID(), pullRequest, false)
}
