package misc

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/live"
	"app/internal/outbound"
	"app/models"
)

// runnerAPI calls GitHub for the runners of an organization with the token of a GitHub App.
type runnerAPI struct {
	*live.Deps
	client *gitsource.Client
	app    *gitsource.Github
}

func newRunnerAPI(ctx context.Context, d *live.Deps, app int64) (*runnerAPI, error) {
	client := gitsource.ForJob(d.Write, d.HTTP, environment(d).Cache)
	source, err := client.Github(ctx, app)
	return &runnerAPI{d, client, source}, err
}

func rawURLEncode(text string) string { return strings.ReplaceAll(url.QueryEscape(text), "+", "%20") }

// object is $response->json() of a reply that is an object.
func object(r *outbound.Response) *apiwrite.Map {
	value, _ := apiwrite.Decode(r.Body)
	m, _ := value.(*apiwrite.Map)
	if m == nil {
		m = apiwrite.M()
	}
	return m
}

func githubError(prefix string, r *outbound.Response) error {
	message := "HTTP " + strconv.Itoa(r.Status)
	if value := object(r).Get("message"); value != nil {
		message = apiwrite.String(value)
	}
	return errors.New(prefix + ": " + message)
}

func (a *runnerAPI) do(ctx context.Context, method, endpoint string, body any) (*outbound.Response, error) {
	if method == http.MethodPost && body == nil {
		body = []any{}
	}
	return a.client.GithubDo(ctx, a.app, endpoint, gitsource.GithubRequest{Method: method, JSON: body, Timeout: 30 * time.Second})
}

// organization returns the name for a path. As in PHP, it first gets a token, whose error comes first.
func (a *runnerAPI) organization(ctx context.Context) (string, error) {
	if _, err := a.client.InstallationToken(ctx, a.app, 0); err != nil {
		return "", err
	}
	name := apiwrite.Trim(a.app.Organization)
	if name == "" {
		return "", errors.New("GitHub Actions runners need a GitHub App that belongs to an organization.")
	}
	return rawURLEncode(name), nil
}

// createGroup creates the runner group of the app. Coolify never uses the default group, because that group can give the
// runners access to more repositories.
func (a *runnerAPI) createGroup(ctx context.Context) (int64, error) {
	organization, err := a.organization(ctx)
	if err != nil {
		return 0, err
	}
	reply, err := a.do(ctx, http.MethodPost, "/orgs/"+organization+"/actions/runner-groups",
		apiwrite.M("name", "Coolify "+a.app.UUID, "visibility", "all", "allows_public_repositories", true))
	if err != nil {
		return 0, err
	}
	id := apiwrite.Int(object(reply).Get("id"))
	if !reply.Successful() || id == 0 {
		return 0, githubError("Could not create a runner group", reply)
	}
	return id, a.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := models.Find[models.GithubApp](u.Ctx, a.app.ID)
		if err == nil && app == nil {
			err = sql.ErrNoRows
		}
		if err != nil {
			return err
		}
		return models.Update(u.Ctx, app, apiwrite.M("runner_group_id", id))
	})
}

// runnerGroup is 0 for an app without a stored group.
func runnerGroup(ctx context.Context, d *live.Deps, id int64) (int64, error) {
	app, err := models.Find[models.GithubApp](d.Write.Context(ctx), id)
	if err != nil || app == nil || app.RunnerGroupID == nil {
		return 0, err
	}
	return *app.RunnerGroupID, nil
}

// register registers a runner for one job. The configuration has the secret of the runner.
func (a *runnerAPI) register(ctx context.Context, name string, labels []string, group int64) (runner int64, configuration string, err error) {
	organization, err := a.organization(ctx)
	if err != nil {
		return 0, "", err
	}
	list := make([]any, len(labels))
	for i, label := range labels {
		list[i] = label
	}
	reply, err := a.do(ctx, http.MethodPost, "/orgs/"+organization+"/actions/runners/generate-jitconfig",
		apiwrite.M("name", name, "runner_group_id", group, "labels", list, "work_folder", "_work"))
	if err != nil {
		return 0, "", err
	}
	body := object(reply)
	configuration = apiwrite.String(body.Get("encoded_jit_config"))
	if !reply.Successful() || strings.TrimSpace(configuration) == "" {
		return 0, "", githubError("Could not register the runner on GitHub", reply)
	}
	if details, ok := body.Get("runner").(*apiwrite.Map); ok {
		runner = apiwrite.Int(details.Get("id"))
	}
	return runner, configuration, nil
}

// cancelRun cancels the workflow run of a job that did not finish, so that GitHub does not wait for a runner that is
// gone. GitHub cannot cancel one job.
func (a *runnerAPI) cancelRun(ctx context.Context, repository string, job int64) error {
	owner, name, found := strings.Cut(repository, "/")
	path := "/repos/" + rawURLEncode(owner)
	if found {
		path += "/" + rawURLEncode(name)
	}
	reply, err := a.do(ctx, http.MethodGet, path+"/actions/jobs/"+itoa(job), nil)
	if err != nil {
		return err
	}
	var details struct {
		Status any
		RunID  any `json:"run_id"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(reply.Body)))
	decoder.UseNumber()
	_ = decoder.Decode(&details)
	if reply.Status == http.StatusNotFound || details.Status == "completed" {
		return nil
	}
	number, _ := details.RunID.(json.Number)
	run, err := number.Int64()
	if !reply.Successful() || err != nil {
		return githubError("Could not read the workflow job", reply)
	}
	if reply, err = a.do(ctx, http.MethodPost, fmt.Sprintf("%s/actions/runs/%d/cancel", path, run), nil); err != nil {
		return err
	}
	if !reply.Successful() && reply.Status != http.StatusConflict {
		return githubError("Could not cancel the workflow run", reply)
	}
	return nil
}

// remove removes a runner from GitHub. GitHub removes the runner of a finished job itself.
func (a *runnerAPI) remove(ctx context.Context, runner int64) error {
	organization, err := a.organization(ctx)
	if err != nil {
		return err
	}
	reply, err := a.do(ctx, http.MethodDelete, "/orgs/"+organization+"/actions/runners/"+itoa(runner), nil)
	if err == nil && !reply.Successful() && reply.Status != http.StatusNotFound {
		err = githubError("Could not remove the runner from GitHub", reply)
	}
	return err
}
