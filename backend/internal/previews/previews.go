// Package previews opens and closes the preview deployments of pull requests for
// webhooks, live jobs and the API. It ports App\Models\ApplicationPreview and
// App\Actions\Application\CleanupPreviewDeployment.
package previews

import (
	"log"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

const kind = "application_preview"

func init() {
	apiwrite.RegisterHook(kind, "saving", func(u *apiwrite.Unit, preview *apiwrite.Record) error {
		if preview.Raw("status") != preview.Original("status") {
			if err := preview.Set("last_online_at", u.Now()); err != nil {
				return err
			}
		}
		if preview.Raw("fqdn") == preview.Original("fqdn") {
			return nil
		}
		fqdn, ports := compose.NormalizeDomainPorts(textOrNil(preview, "fqdn"), array(preview, "domain_port_overrides"))
		return setDomain(preview, fqdn, ports)
	})
}

func textOrNil(rec *apiwrite.Record, field string) *string {
	if rec.Raw(field) == nil {
		return nil
	}
	text := rec.Text(field)
	return &text
}

func array(rec *apiwrite.Record, field string) *php.Array {
	value, _ := php.DecodeJSON(apiwrite.String(rec.Raw(field))).(*php.Array)
	return value
}

func setDomain(preview *apiwrite.Record, fqdn *string, ports *php.Array) error {
	var domain, overrides any
	if fqdn != nil {
		domain = *fqdn
	}
	if ports != nil {
		value, err := apiwrite.Decode([]byte(php.EncodeJSON(ports)))
		if err != nil {
			return err
		}
		overrides = value
	}
	if err := preview.Set("fqdn", domain); err != nil {
		return err
	}
	return preview.Set("domain_port_overrides", overrides)
}

// Find reads the preview of a pull request. It is nil when none exists.
func Find(u *apiwrite.Unit, app *apiwrite.Record, pullRequest int64) (*apiwrite.Record, error) {
	found, err := u.List(kind, "id", "application_id=$1 AND pull_request_id=$2", app.ID(), pullRequest)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return found[0], nil
}

// PullRequest is a pull or merge request as a Git provider reports it.
type PullRequest struct {
	Provider string // git_type
	ID       int64
	URL      string
	Commit   string // The head commit, or "" when it is not known.
	Fork     bool
}

// Open creates the preview when it does not exist and gives it a domain. It then
// records where the pull request comes from: a fork needs an approval.
func Open(u *apiwrite.Unit, app *apiwrite.Record, pr PullRequest) (*apiwrite.Record, error) {
	preview, err := Find(u, app, pr.ID)
	if err != nil {
		return nil, err
	}
	if preview == nil {
		preview, err = u.Create(kind, apiwrite.M("git_type", pr.Provider, "application_id", app.ID(), "pull_request_id", pr.ID, "pull_request_html_url", pr.URL))
		if err == nil {
			err = GenerateDomain(u, app, preview, compose.PreviewDomains{})
		}
		if err != nil {
			return nil, err
		}
	}
	return preview, RecordOrigin(u, preview, pr.Fork, pr.Commit)
}

// RecordOrigin is recordSameRepository() and markForkPullRequest(). A pending
// approval of an older commit becomes invalid at once.
func RecordOrigin(u *apiwrite.Unit, preview *apiwrite.Record, fork bool, commit string) error {
	for _, column := range []struct {
		name  string
		value bool
	}{{"is_same_repository", !fork}, {"is_fork_pull_request", fork}} {
		if preview.Get(column.name) == column.value {
			continue
		}
		if err := preview.Set(column.name, column.value); err != nil {
			return err
		}
		if err := u.Save(preview); err != nil {
			return err
		}
	}
	// Laravel's query builder adds updated_at to the update.
	_, err := u.Tx.ExecContext(u.Ctx, `UPDATE application_previews SET pending_approval_commit=NULL,updated_at=$3
 WHERE id=$1 AND pending_approval_commit IS NOT NULL AND pending_approval_commit<>$2 AND deleted_at IS NULL`,
		preview.ID(), strings.ToLower(commit), u.Now().Format("2006-01-02 15:04:05"))
	return err
}

// GenerateDomain is generate_preview_fqdn(), or generate_preview_fqdn_compose()
// for a Compose application. An application with an old Compose parser gives
// composestore.ErrOldParser.
func GenerateDomain(u *apiwrite.Unit, app, preview *apiwrite.Record, options compose.PreviewDomains) error {
	state := &compose.Preview{
		ID: int(preview.ID()), PullRequestID: int(apiwrite.Int(preview.Raw("pull_request_id"))),
		FQDN: textOrNil(preview, "fqdn"), DomainPortOverrides: array(preview, "domain_port_overrides"), ComposeDomains: textOrNil(preview, "docker_compose_domains"),
	}
	if app.Raw("build_pack") == "dockercompose" {
		if apiwrite.String(app.Raw("compose_parsing_version")) != "5" {
			return composestore.ErrOldParser
		}
		loaded, err := composestore.LoadApplication(u, app)
		if err != nil {
			return err
		}
		if err := compose.GeneratePreviewDomains(loaded.State, state, options); err != nil {
			return err
		}
		if err := loaded.Save(); err != nil {
			return err
		}
		if err := preview.Set("docker_compose_domains", *state.ComposeDomains); err != nil {
			return err
		}
	} else {
		a := &compose.Application{
			Resource: compose.Resource{UUID: app.UUID(), Generator: compose.RandomGenerator{}}, FQDN: textOrNil(app, "fqdn"),
			ComposeDomains: textOrNil(app, "docker_compose_domains"), DomainPortOverrides: array(app, "domain_port_overrides"),
			PreviewURLTemplate: app.Text("preview_url_template"),
		}
		if options.WithoutApplicationDomain {
			server, err := serverOf(u, app)
			if err == nil {
				a.Server, err = composestore.LoadServer(u, server)
			}
			if err != nil {
				return err
			}
		}
		if changed, err := compose.GeneratePreviewDomain(a, state, options); err != nil || !changed {
			return err
		}
	}
	if err := setDomain(preview, state.FQDN, state.DomainPortOverrides); err != nil {
		return err
	}
	return u.Save(preview)
}

func serverOf(u *apiwrite.Unit, app *apiwrite.Record) (id int64, err error) {
	table := "standalone_dockers"
	if app.Raw("destination_type") == `App\Models\SwarmDocker` {
		table = "swarm_dockers"
	}
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT server_id FROM "+table+" WHERE id=$1", app.Raw("destination_id")).Scan(&id)
	return id, err
}

// Closed is the result of Close.
type Closed struct {
	CancelledDeployments, KilledContainers int
	ServerDown                             bool // The preview stays, because its server is not functional.
}

// Close is CleanupPreviewDeployment::run(): it cancels the deployments of the
// pull request, removes its containers and starts the job that deletes the
// preview. preview can be nil. It commits the rows before each SSH command.
func Close(u *apiwrite.Unit, app, preview *apiwrite.Record, pullRequest int64) (Closed, error) {
	var result Closed
	// GitHub must not show a closed pull request as deployed, also when the server is down.
	if err := deactivate(u, app, pullRequest); err != nil {
		return result, err
	}
	id, err := serverOf(u, app)
	if err != nil {
		return result, err
	}
	server, err := stopping.LoadServer(u.Ctx, u.DB, id, false)
	if err != nil {
		return result, err
	}
	if server == nil {
		return result, stopping.ErrNoServer
	}
	if !server.Functional() {
		result.ServerDown = true
		return result, nil
	}

	active, err := u.List("application_deployment_queue", "id", "application_id=$1 AND pull_request_id=$2 AND status IN ('queued','in_progress')", strconv.FormatInt(app.ID(), 10), pullRequest)
	if err != nil {
		return result, err
	}
	for _, deployment := range active {
		if err := cancel(u, deployment); err != nil {
			log.Printf("cannot cancel deployment %d of a closed pull request", deployment.ID())
			if err := u.Restart(); err != nil {
				return result, err
			}
			continue
		}
		result.CancelledDeployments++
		if err := u.Commit(); err != nil {
			return result, err
		}
		removeHelper(u, server, deployment.Text("deployment_uuid"))
	}
	if err := u.Commit(); err != nil {
		return result, err
	}
	if result.CancelledDeployments > 0 {
		if err := deployqueue.Advance(u, app, id); err != nil {
			log.Print("cannot advance the deployment queue after closing a preview")
			if err := u.Restart(); err != nil {
				return result, err
			}
		}
		if err := u.Commit(); err != nil {
			return result, err
		}
	}
	if result.KilledContainers, err = removeContainers(u, server, app.UUID(), pullRequest); err != nil {
		log.Printf("cannot stop the containers of pull request %d", pullRequest)
	}
	if preview == nil {
		if preview, err = Find(u, app, pullRequest); err != nil {
			return result, err
		}
	}
	if preview != nil {
		u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{"resource": handoff.Model("ApplicationPreview", preview.ID())}})
	}
	return result, nil
}

// deactivate is SyncGithubDeploymentJob::deactivatePullRequest().
func deactivate(u *apiwrite.Unit, app *apiwrite.Record, pullRequest int64) error {
	deployments, err := u.List("application_deployment_queue", "id", "application_id=$1 AND pull_request_id=$2 AND (github_deployment_state IS NULL OR github_deployment_state<>'inactive')", strconv.FormatInt(app.ID(), 10), pullRequest)
	for _, deployment := range deployments {
		u.Dispatch(handoff.Job{Class: `App\Jobs\SyncGithubDeploymentJob`, Args: handoff.Args{"deploymentQueueId": deployment.ID(), "deactivate": true}})
	}
	return err
}

func cancel(u *apiwrite.Unit, deployment *apiwrite.Record) error {
	if err := deployment.Set("status", deployqueue.Cancelled); err != nil {
		return err
	}
	if err := u.Save(deployment); err != nil {
		return err
	}
	return deployqueue.LogOf(deployment).Add(u, deployqueue.Entry{Text: "Deployment cancelled: Pull request closed.", Error: true})
}

// removeHelper removes the helper container of a deployment. It can already be gone.
func removeHelper(u *apiwrite.Unit, server *stopping.Server, uuid string) {
	name := remote.Quote(uuid)
	found, err := u.Remote.Run(u.Ctx, server.Server.Server, []string{"docker ps -a --filter name=" + name + " --format '{{.Names}}'"}, remote.Opts{})
	if err == nil && !apiwrite.Blank(found.Text) && apiwrite.Bool(found.Text) {
		_, _ = u.Remote.Run(u.Ctx, server.Server.Server, []string{"docker rm -f " + name}, remote.Opts{})
	}
}

func removeContainers(u *apiwrite.Unit, server *stopping.Server, uuid string, pullRequest int64) (killed int, err error) {
	run := func(command string) error {
		_, err := u.Remote.Run(u.Ctx, server.Server.Server, []string{command}, remote.Opts{})
		if err == nil {
			killed++
		}
		return err
	}
	if server.IsSwarm() {
		return killed, run("docker stack rm " + remote.Quote(uuid+"-"+strconv.FormatInt(pullRequest, 10)))
	}
	containers, err := stopping.Deps{Env: &serverstate.Env{Remote: u.Remote}}.ApplicationContainers(u.Ctx, server, uuid, pullRequest, false)
	if err != nil {
		return 0, err
	}
	for _, container := range containers {
		if apiwrite.Bool(container.Names) {
			if err := run("docker rm -f " + remote.Quote(container.Names)); err != nil {
				return killed, err
			}
		}
	}
	return killed, nil
}
