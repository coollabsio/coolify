package misc

import (
	"context"
	"net/http"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/live"
)

// RunnerProblem is an error of the GitHub API for runners, with a text for the user.
type RunnerProblem struct{ error }

func (p RunnerProblem) Unwrap() error { return p.error }

// EnsureRunnerGroup is GithubRunnerApi::ensureRunnerGroup(). standard tells that the group is the default one of the
// organization, which can have access to more repositories.
func EnsureRunnerGroup(ctx context.Context, d *live.Deps, app int64) (standard bool, err error) {
	standard, err = ensureRunnerGroup(ctx, d, app)
	if err != nil && ctx.Err() == nil {
		err = RunnerProblem{err}
	}
	return standard, err
}

func ensureRunnerGroup(ctx context.Context, d *live.Deps, app int64) (standard bool, err error) {
	api, err := newRunnerAPI(ctx, d, app)
	if err != nil {
		return false, err
	}
	organization, err := api.organization(ctx)
	if err != nil {
		return false, err
	}
	groups, err := column[int64](ctx, d.DB, `SELECT coalesce(runner_group_id, 0) FROM github_apps WHERE id=$1`, app)
	if err != nil {
		return false, err
	}
	if len(groups) > 0 && groups[0] != 0 {
		reply, err := api.do(ctx, http.MethodGet, "/orgs/"+organization+"/actions/runner-groups/"+strconv.FormatInt(groups[0], 10), nil)
		if err != nil {
			return false, err
		}
		if reply.Successful() {
			return apiwrite.Bool(object(reply).Get("default")), nil
		}
		if reply.Status != http.StatusNotFound {
			return false, githubError("Could not read the runner group", reply)
		}
	}
	_, err = api.createGroup(ctx)
	return false, err
}
