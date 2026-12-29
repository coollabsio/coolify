package application

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/stopping"
	"app/models"
)

const registryDeploymentsLimit = 10

// AllowsRollbackTo is allowsRollbackTo(). Any other commit, for example one of an
// unmerged pull request, is refused, because a rollback builds a missing image
// from source.
func AllowsRollbackTo(u *apiwrite.Unit, app *models.Application, tag string) (bool, error) {
	deployed, err := models.Exists[models.ApplicationDeploymentQueue](u.Ctx, "application_id=$1 AND status='finished' AND pull_request_id=0 AND NOT rollback AND commit=$2", strconv.FormatInt(app.ID, 10), tag)
	if err != nil || deployed {
		return deployed, err
	}
	_, images, err := RollbackImages(u, app)
	return slices.ContainsFunc(images, func(image any) bool { return image.(*apiwrite.Map).Get("tag") == tag }), err
}

var previewTag = regexp.MustCompile(`\Apr-[0-9]+(-|\z)`)

// RollbackImages is GetRollbackImages: the images on the server, and those of
// recent deployments in the registry. current is nil or the tag that runs.
func RollbackImages(u *apiwrite.Unit, app *models.Application) (current any, images []any, err error) {
	images = []any{}
	listed := map[string]bool{}
	add := func(tag string, created any, source string) {
		if !listed[tag] {
			listed[tag] = true
			images = append(images, apiwrite.M("tag", tag, "created_at", created, "is_current", tag == current, "source", source))
		}
	}
	server, err := ServerOf(u, app)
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
	if pack := app.BuildPack; apiwrite.Blank(phpvalue.OrEmpty(app.DockerRegistryImageName)) || pack == "dockerimage" || pack == "dockercompose" || !apiwrite.Blank(phpvalue.OrEmpty(app.Dockerfile)) {
		return current, images, nil
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT commit,max(updated_at)::text AS deployed_at FROM application_deployment_queues
 WHERE application_id=$1 AND status='finished' AND pull_request_id=0 AND commit IS NOT NULL AND commit<>'HEAD'
 GROUP BY commit ORDER BY deployed_at DESC LIMIT $2`, strconv.FormatInt(app.ID, 10), registryDeploymentsLimit)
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

func repositoriesOf(app *models.Application) []string {
	if app.BuildPack == "dockercompose" {
		names := compose.ServiceNames(phpvalue.OrEmpty(app.DockerComposeRaw))
		for i, name := range names {
			names[i] = app.UUID + "_" + name
		}
		return names
	}
	if name := phpvalue.OrEmpty(app.DockerRegistryImageName); apiwrite.Bool(name) {
		return []string{name}
	}
	return []string{app.UUID}
}

// currentTag is nil when no container runs, or when the running containers use
// different tags, as during a rolling update.
func currentTag(u *apiwrite.Unit, server *stopping.Server, app *models.Application, repositories []string) (any, error) {
	containers, err := ContainersOf(u, server, app, 0)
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
