// Package webhooks receives the webhooks of git providers and Stripe. It ports
// app/Http/Controllers/Webhook. The routes have no API token: a signature or a
// secret protects each of them.
package webhooks

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/gitevents"
	"app/internal/memorybudget"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/remote"
	"app/models"
)

// GitHub limits a payload to 25 MB.
const maxBody = 26 << 20

// maxValues limits the memory of a decoded payload, which nobody has signed yet. A payload of 25 MB with real commits has fewer.
const maxValues = 1_000_000

const (
	githubApp = `App\Models\GithubApp`
	gitlabApp = `App\Models\GitlabApp`
	giteaApp  = `App\Models\GiteaApp`
)

// delivery is one webhook request.
type delivery struct {
	*apiwrite.Call
	body    []byte
	payload payload
	push    configPush
	replies []any   // *apiwrite.Map, or a failedCheck
	stacks  []int64 // The cluster stacks that this push deploys.
}

// failedCheck is a secret check that failed or did not run. Its application gets
// no reply. key is the failure counter, or "" when the attempt does not count.
type failedCheck struct {
	key    string
	locked bool
}

// queueFull ends the delivery, so that the provider sends it again later.
type queueFull string

func (e queueFull) Error() string { return string(e) }

type receiver func(d *delivery) (*apiwrite.Response, error)

// handle runs receive. invalid makes the reply for a payload with a wrong field.
func handle(receive receiver, invalid func(message string) any) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		var memory memorybudget.Reservation
		defer memory.Release()
		if !memory.Add(bodyMemory(c.R)) {
			return busy(), nil
		}
		body, err := io.ReadAll(http.MaxBytesReader(nil, c.R.Body, maxBody))
		if err != nil {
			return nil, apiwrite.FailMessage(http.StatusRequestEntityTooLarge, "The payload is too large.")
		}
		decoded, err := readPayload(body, &memory)
		if errors.Is(err, errBusy) {
			return busy(), nil
		}
		if err != nil {
			return nil, apiwrite.FailMessage(http.StatusRequestEntityTooLarge, "The payload is too large.")
		}
		d := &delivery{Call: c, body: body, payload: decoded}
		// Closing a preview runs commands on its server.
		c.SlowReply(5 * time.Minute)
		// A provider can close the connection before all deployments are queued.
		if err := c.Detach(); err != nil {
			return nil, err
		}
		response, err := receive(d)
		var field invalidField
		var full queueFull
		switch {
		case errors.As(err, &field):
			response, err = &apiwrite.Response{Status: http.StatusOK, Body: invalid(field.Error())}, nil
		case errors.As(err, &full):
			response, err = &apiwrite.Response{Status: http.StatusTooManyRequests, Body: apiwrite.HTML(full), Header: http.Header{"Retry-After": {"60"}}}, nil
		case err != nil:
			// PHP keeps what it did for the applications before the failed one.
			if failed := c.Restart(); failed != nil {
				return nil, failed
			}
		}
		if failed := d.flush(); failed != nil {
			return nil, failed
		}
		if failed := c.Commit(); failed != nil {
			return nil, failed
		}
		return response, err
	}
}

// bodyMemory is the size of the body and of its copies. The decoder copies each text. Nginx always sends the length.
func bodyMemory(r *http.Request) int64 {
	if r.ContentLength < 0 {
		return 2 * maxBody
	}
	return 2 * min(r.ContentLength, maxBody)
}

func busy() *apiwrite.Response {
	return &apiwrite.Response{Status: http.StatusServiceUnavailable, Body: apiwrite.M("message", "Too many large requests. Try again later."), Header: http.Header{"Retry-After": {"30"}}}
}

func say(text string) (*apiwrite.Response, error) {
	return &apiwrite.Response{Status: http.StatusOK, Body: apiwrite.HTML(text)}, nil
}

func plain(message string) any { return apiwrite.HTML(message) }

func status(status, message string) *apiwrite.Map {
	return apiwrite.M("status", status, "message", message)
}

func failed(message string) any { return status("failed", message) }

func (d *delivery) reply(pairs ...any) { d.replies = append(d.replies, apiwrite.M(pairs...)) }

func (d *delivery) sendReplies() (*apiwrite.Response, error) {
	if d.replies == nil {
		d.replies = []any{}
	}
	return apiwrite.JSON(http.StatusOK, d.replies)
}

// header is $request->header($name). ok is false when the header is missing.
func (d *delivery) header(names ...string) (value string, ok bool) {
	for _, name := range names {
		if values := d.R.Header.Values(name); len(values) > 0 {
			return values[0], true
		}
	}
	return "", false
}

func (d *delivery) headerText(names ...string) string {
	value, _ := d.header(names...)
	return value
}

// sha256Signature is Str::after($request->header('X-Hub-Signature-256'), 'sha256=').
func (d *delivery) sha256Signature() string {
	value := d.headerText("X-Hub-Signature-256")
	if _, after, ok := strings.Cut(value, "sha256="); ok {
		return after
	}
	return value
}

const neutralMessage = "No matching application or invalid signature."

// refuseManual is unauthenticatedManualWebhookResponse(). It is the same for an
// unknown repository and for a wrong secret.
func refuseManual() (*apiwrite.Response, error) {
	return apiwrite.JSON(http.StatusOK, []any{status("failed", neutralMessage)})
}

func manualSecret[T *models.Application | *models.NodeWorkload](provider string, owner T) *models.Secret {
	pick := func(github, gitlab, bitbucket, gitea *models.Secret) *models.Secret {
		switch provider {
		case "github":
			return github
		case "gitlab":
			return gitlab
		case "bitbucket":
			return bitbucket
		}
		return gitea
	}
	switch owner := any(owner).(type) {
	case *models.Application:
		return pick(owner.ManualWebhookSecretGitHub, owner.ManualWebhookSecretGitLab, owner.ManualWebhookSecretBitbucket, owner.ManualWebhookSecretGitea)
	case *models.NodeWorkload:
		return pick(owner.ManualWebhookSecretGitHub, owner.ManualWebhookSecretGitLab, owner.ManualWebhookSecretBitbucket, owner.ManualWebhookSecretGitea)
	}
	return nil
}

// checkSecret checks the secret of one application or cluster application for a
// manual webhook. It reports false after it recorded the failure.
func (d *delivery) checkSecret[T *models.Application | *models.NodeWorkload](provider string, owner T, more *apiwrite.Map, verify func(secret string) (reason string)) (bool, error) {
	var uuid, name, prefix string
	switch owner := any(owner).(type) {
	case *models.Application:
		uuid, name, prefix = owner.UUID, owner.Name, "application"
	case *models.NodeWorkload:
		uuid, name, prefix = owner.UUID, owner.Name, "workload"
	}
	secret := manualSecret(provider, owner).Text(d.Crypt)
	context := apiwrite.M(prefix+"_uuid", uuid, prefix+"_name", name)
	for _, key := range more.Keys() {
		context.Set(key, more.Get(key))
	}
	if !apiwrite.Bool(secret) {
		d.replies = append(d.replies, failedCheck{})
		return false, d.WebhookFailure(provider, "webhook_secret_missing", context)
	}
	// A locked application is refused before its secret is compared, so the reply does not tell whether the guess was right.
	key := d.failureKey(provider, uuid, secret)
	if locked, err := d.locked(key); err != nil || locked {
		d.replies = append(d.replies, failedCheck{key, true})
		return false, err
	}
	if reason := verify(secret); reason != "" {
		if reason == "malformed_signature" {
			key = ""
		}
		d.replies = append(d.replies, failedCheck{key: key})
		return false, d.WebhookFailure(provider, reason, context)
	}
	if _, ok := any(owner).(*models.Application); ok {
		return true, d.recordWebhook("application", uuid)
	}
	return true, nil
}

// manualReply is manualWebhookResponse(). Failures count only when no
// application accepted the delivery.
func (d *delivery) manualReply(attempt string) (*apiwrite.Response, error) {
	accepted := slices.DeleteFunc(slices.Clone(d.replies), func(reply any) bool { _, failed := reply.(failedCheck); return failed })
	if len(accepted) > 0 || len(d.replies) == 0 {
		d.replies = accepted
		return d.sendReplies()
	}
	counted, locked := []string{}, ""
	for _, reply := range d.replies {
		check := reply.(failedCheck)
		switch {
		case check.locked && locked == "":
			locked = check.key
		case !check.locked && check.key != "" && !slices.Contains(counted, check.key):
			counted = append(counted, check.key)
			if err := d.recordFailure(check.key, attempt); err != nil {
				return nil, err
			}
		}
	}
	if locked == "" {
		return refuseManual()
	}
	until, err := d.redisInt(locked + ":timer")
	if err != nil {
		return nil, err
	}
	return &apiwrite.Response{
		Status: http.StatusTooManyRequests,
		Body:   status("failed", "Too many failed webhook authentication attempts. Try again later."),
		Header: http.Header{"Retry-After": {strconv.FormatInt(max(until-d.Now().Unix(), 1), 10)}},
	}, nil
}

// recordWebhook is TransferFinishChecklist::recordWebhook(). It shows after a
// server transfer that the provider reaches this instance.
func (d *delivery) recordWebhook(kind, uuid string) error {
	if apiwrite.Blank(uuid) {
		return nil
	}
	at := d.Now().Format("2006-01-02T15:04:05-07:00")
	return d.Effects.Redis.Set(d.Ctx, d.Effects.Prefix+"transfer-finish:webhook:"+kind+":"+uuid, fmt.Sprintf(`s:%d:"%s";`, len(at), at), 60*24*time.Hour).Err()
}

// target is what a delivery needs of an application.
type target struct {
	app                             *models.Application
	server                          int64
	functional                      bool
	autoDeploy, previews, publicPRs bool
}

func (d *delivery) target(app *models.Application) (*target, error) {
	t := &target{app: app}
	err := d.Tx.QueryRowContext(d.Ctx, `SELECT s.id,`+remote.FunctionalServer+`,
 COALESCE(a.is_auto_deploy_enabled,false),COALESCE(a.is_preview_deployments_enabled,false),COALESCE(a.is_pr_deployments_public_enabled,false)
 FROM `+apiwrite.Destination(phpvalue.OrEmpty(app.DestinationType)).Table+` x JOIN servers s ON s.id=x.server_id AND s.deleted_at IS NULL LEFT JOIN server_settings t ON t.server_id=s.id
 LEFT JOIN application_settings a ON a.application_id=$2 WHERE x.id=$1`, app.DestinationID, app.ID).
		Scan(&t.server, &t.functional, &t.autoDeploy, &t.previews, &t.publicPRs)
	return t, err
}

// byServer is ->groupBy(server): the applications of the first server come first.
func (d *delivery) byServer(apps []*models.Application) ([]*target, error) {
	order, groups := []int64{}, map[int64][]*target{}
	for _, app := range apps {
		t, err := d.target(app)
		if err != nil {
			return nil, err
		}
		if groups[t.server] == nil {
			order = append(order, t.server)
		}
		groups[t.server] = append(groups[t.server], t)
	}
	out := []*target{}
	for _, server := range order {
		out = append(out, groups[server]...)
	}
	return out, nil
}

// watched is webhookPushMatchesWatchPaths().
func (d *delivery) watched(app *models.Application, files []string, known bool) (bool, error) {
	if !known || apiwrite.Blank(phpvalue.OrEmpty(app.WatchPaths)) {
		return true, nil
	}
	return gitevents.WatchPaths(d.Unit, app, files)
}

func watchDetails(app *models.Application, files []string) *apiwrite.Map {
	return apiwrite.M("changed_files", files, "watch_paths", strings.Split(phpvalue.OrEmpty(app.WatchPaths), "\n"))
}

func (d *delivery) queue(r deployqueue.Request) (deployqueue.Result, error) {
	if r.UUID == "" {
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return deployqueue.Result{}, err
		}
		r.UUID = uuid
	}
	r.Webhook, r.WaitsForConfig = true, d.wait
	result, err := deployqueue.Queue(d.Unit, r)
	if err == nil && result.Status == deployqueue.StatusFull {
		err = queueFull(result.Message)
	}
	return result, err
}

// audited is the audit event webhook.deployment.queued.
func (d *delivery) audited(provider, mode string, app *models.Application, uuid, commit string, more ...any) error {
	context := apiwrite.M("provider", provider, "mode", mode, "application_uuid", app.UUID, "application_name", app.Name,
		"deployment_uuid", uuid, "commit", phpvalue.OrNil(commit))
	for i := 0; i+1 < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return d.Audit("webhook.deployment.queued", context)
}

// deployPreview creates the preview when it is new, and queues its deployment.
func (d *delivery) deployPreview(app *models.Application, pr previews.PullRequest) (deployqueue.Result, error) {
	if _, err := previews.Open(d.Unit, app, pr); err != nil {
		return deployqueue.Result{}, err
	}
	commit := pr.Commit
	if pr.Provider != "bitbucket" {
		commit = orHead(commit) // PHP passes null for Bitbucket, which deploys git_commit_sha.
	}
	return d.queue(deployqueue.Request{Application: app, PullRequest: pr.ID, Commit: commit, GitType: &pr.Provider})
}

// closePreview removes the preview of a closed pull request. It reports false without a preview.
func (d *delivery) closePreview(app *models.Application, pr int64) (bool, error) {
	preview, err := previews.Find(d.Unit, app, pr)
	if err != nil || preview == nil {
		return false, err
	}
	_, err = previews.Close(d.Unit, app, preview, pr)
	return true, err
}

func orHead(commit string) string {
	if commit == "" {
		return "HEAD"
	}
	return commit
}
