package mcp

import (
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/services"
	"app/models"
)

func init() {
	register("control", "deploy", controlTool)
	register("deploy", "deploy", deployTool)
	register("cancel_deployment", "deploy", cancelDeployment)
}

// refusal is an exception whose message PHP shows to the client.
type refusal string

func (r refusal) Error() string { return string(r) }

func controlTool(c *call) (*response, error) {
	kind, _ := c.args.Get("resource").(string)
	if !slices.Contains([]string{"application", "database", "service", "service_application", "service_database"}, kind) {
		return c.fail("resource must be application, database, service, service_application, or service_database.")
	}
	action, _ := c.args.Get("action").(string)
	if !slices.Contains([]string{"start", "stop", "restart"}, action) {
		return c.fail("action must be start, stop, or restart.")
	}
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	if action == "stop" {
		if refused, err := c.ensureConfirmed("stop"); refused != nil || err != nil {
			return refused, err
		}
	}
	if part, ok := strings.CutPrefix(kind, "service_"); ok {
		return c.controlPart(kind, part, action, uuid)
	}
	r, refused, err := c.resource(kind)
	if refused != nil || err != nil {
		return refused, err
	}
	reply := m("ok", true, "resource", kind, "uuid", uuid, "action", action)
	var stopped error
	err = c.write(func(u *apiwrite.Unit) error {
		record, err := u.Load(r.model, "id=$1", r.id)
		if err != nil {
			return err
		}
		if record == nil {
			return fmt.Errorf("the %s was deleted during the request", kind)
		}
		var result fields
		switch kind {
		case "application":
			result, err = controlApplication(u, record, action)
		case "database":
			result, err = controlDatabase(u, record, action, r.state())
		default:
			result, err = controlService(u, record, action, r.state())
		}
		if refused, ok := err.(refusal); ok {
			// The rows stay, for example an old activity that is marked as failed.
			stopped = refused
			return nil
		}
		if err != nil {
			return err
		}
		for _, key := range result.Keys() {
			reply.Set(key, result.Get(key))
		}
		return u.Audit("mcp.control", m("team_id", c.p.TeamID, "resource", kind, "action", action, "resource_uuid", uuid))
	})
	if err != nil {
		return nil, err
	}
	if stopped != nil {
		secrets, err := c.secretsOf(r.model, r.id)
		if err != nil {
			return nil, err
		}
		return c.fail(secrets.Redact(stopped.Error()), "resource_uuid", uuid)
	}
	return c.success(c.respond(reply, nil, nil), "resource_uuid", uuid, "action", action)
}

// secretsOf is logRedactionSecretsFor().
func (c *call) secretsOf(model string, id int64) (redaction.Secrets, error) {
	return redaction.LogSecrets(c.ctx, c.s.Write, morph(model), id, redaction.LogOptions{})
}

func record(r *apiwrite.Record) any {
	return handoff.Model(strings.TrimPrefix(r.Model.Class, `App\Models\`), r.ID())
}

func controlApplication(u *apiwrite.Unit, app *apiwrite.Record, action string) (fields, error) {
	if action == "stop" {
		u.Dispatch(handoff.Job{Class: `App\Actions\Application\StopApplication`, Args: handoff.Args{"application": record(app), "previewDeployments": false, "dockerCleanup": true}})
		return m("message", "Application stopping request queued."), nil
	}
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	result, err := deployqueue.Queue(u, deployqueue.Request{Application: app, UUID: uuid, RestartOnly: action == "restart", MCP: true})
	if apiwrite.IsDenied(err) {
		return nil, refusal(deployqueue.BuildServerMessage)
	}
	if err != nil {
		return nil, err
	}
	if result.Status == deployqueue.StatusSkipped || result.Status == deployqueue.StatusFull {
		return m("message", result.Message, "deployment_uuid", orNull(result.UUID)), nil
	}
	message := "Deployment request queued."
	if action == "restart" {
		message = "Restart request queued."
	}
	return m("message", message, "deployment_uuid", uuid, "next_tools", []any{suggest("get_deployment", m("uuid", uuid), "Poll deployment status")}), nil
}

func orNull(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func controlDatabase(u *apiwrite.Unit, database *apiwrite.Record, action, status string) (fields, error) {
	if action == "stop" {
		u.Dispatch(handoff.Job{Class: `App\Actions\Database\StopDatabase`, Args: handoff.Args{"database": record(database)}})
		return m("message", "Database stopping request queued."), nil
	}
	if action == "start" && strings.Contains(status, "running") {
		return m("message", "Database is already running."), nil
	}
	reason, err := databaseops.PrerequisiteError(u, database)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, refusal(reason)
	}
	token, err := databaseops.Reserve(u, database.UUID())
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, refusal(databaseops.InProgress)
	}
	if action == "restart" {
		databaseops.DispatchReserved(u, `App\Actions\Database\RestartDatabase`, database, token)
		return m("message", "Database restart request queued."), nil
	}
	databaseops.DispatchReserved(u, `App\Actions\Database\StartDatabase`, database, token)
	return m("message", "Database starting request queued."), nil
}

func controlService(u *apiwrite.Unit, service *apiwrite.Record, action, status string) (fields, error) {
	queue := func(class, message string, args handoff.Args) (fields, error) {
		args["service"] = record(service)
		u.Dispatch(handoff.Job{Class: `App\Actions\Service\` + class, Args: args})
		return m("message", message), nil
	}
	switch {
	case action == "stop":
		return queue("StopService", "Service stopping request queued.", handoff.Args{})
	case action == "start" && strings.Contains(status, "running"):
		return m("message", "Service is already running."), nil
	}
	busy, err := databaseops.Busy(u, service.UUID(), "")
	if err != nil {
		return nil, err
	}
	if busy {
		return nil, refusal(services.InProgress)
	}
	if action == "restart" {
		return queue("RestartService", "Service restart request queued.", handoff.Args{"pullLatestImages": false})
	}
	return queue("StartService", "Service starting request queued.", handoff.Args{"pullLatestImages": true})
}

func (c *call) controlPart(kind, part, action, uuid string) (*response, error) {
	service, ok := c.text("service_uuid")
	if !ok {
		return c.fail("service_uuid argument is required for " + kind + ".")
	}
	result, refused := c.callAPI(http.MethodPost, "services/{service_uuid}/"+part+"s/{uuid}/"+action, m("service_uuid", service, "uuid", uuid), nil)
	if refused != "" {
		return c.fail(refused, "resource_uuid", uuid)
	}
	context := m("resource_uuid", uuid, "service_uuid", service, "action", action, "status", result.status)
	if result.status >= 400 {
		return c.failWith(result.message(), context)
	}
	if err := c.write(func(u *apiwrite.Unit) error {
		return u.Audit("mcp.control", m("team_id", c.p.TeamID, "resource", kind, "action", action, "resource_uuid", uuid, "service_uuid", service))
	}); err != nil {
		return nil, err
	}
	return c.succeed(m("ok", true, "resource", kind, "uuid", uuid, "service_uuid", service, "action", action, "message", result.body.Get("message")), context)
}

func (c *call) succeed(data, context fields) (*response, error) {
	text, err := encodeText(c.respond(data, nil, nil))
	if err != nil {
		return nil, err
	}
	return &response{text: text}, c.audit("success", context)
}

func deployTool(c *call) (*response, error) {
	uuid, tag := c.args.Get("uuid"), c.args.Get("tag")
	byUUID, byTag := uuid != nil && uuid != "", tag != nil && tag != ""
	if byUUID == byTag {
		return c.fail("Give exactly one of uuid or tag.")
	}
	cancel := deployqueue.CancelNone
	if value := c.args.Get("cancel_previous"); value != nil {
		cancel = deployqueue.Cancel(strings.ToLower(phpvalue.Trim(apiwrite.String(value))))
	}
	if !slices.Contains([]deployqueue.Cancel{deployqueue.CancelNone, deployqueue.CancelQueued, deployqueue.CancelBuilding}, cancel) {
		return c.fail("cancel_previous must be one of: none, queued, building.")
	}
	force := truth(c.args.Get("force"))
	if byTag {
		return c.deployTag(tag, force, cancel)
	}
	name, ok := uuid.(string)
	if !ok {
		return c.fail("uuid argument is required.")
	}
	app, err := c.find("application", name)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return c.missing("Application", name)
	}
	pullRequest := int64(0)
	if value := c.args.Get("pull_request_id"); value != nil {
		pullRequest = intOf(value)
	}
	if pullRequest < 0 || pullRequest > 2147483647 {
		return c.fail("pull_request_id must be between 0 and 2147483647.", "resource_uuid", name)
	}
	deployment, err := apiwrite.NewPublicID()
	if err != nil {
		return nil, err
	}
	var result deployqueue.Result
	queued := false
	if err := c.write(func(u *apiwrite.Unit) error {
		record, err := u.Load("application", "id=$1", app.id)
		if err != nil {
			return err
		}
		if record == nil {
			return fmt.Errorf("the application was deleted during the request")
		}
		result, err = deployqueue.Queue(u, deployqueue.Request{Application: record, UUID: deployment, PullRequest: pullRequest, Force: force, MCP: true, CancelPrevious: cancel})
		if err != nil {
			return err
		}
		if queued = result.Status != deployqueue.StatusSkipped && result.Status != deployqueue.StatusFull; !queued {
			return nil
		}
		return u.Audit("mcp.deploy", m("team_id", c.p.TeamID, "application_uuid", name, "deployment_uuid", deployment, "force_rebuild", force, "pull_request_id", pullRequest))
	}); apiwrite.IsDenied(err) {
		return c.fail(deployqueue.BuildServerMessage, "resource_uuid", name)
	} else if err != nil {
		return nil, err
	}
	if !queued {
		return c.success(c.respond(m("ok", false, "message", result.Message, "deployment_uuid", orNull(result.UUID)), nil, nil), "resource_uuid", name)
	}
	return c.success(c.respond(m("ok", true, "message", "Deployment request queued.", "application_uuid", name, "deployment_uuid", deployment, "force", force, "pull_request_id", pullRequest,
		"next_tools", []any{suggest("get_deployment", m("uuid", deployment, "include_log_summary", true), "Poll status / failure summary")}), nil, nil),
		"resource_uuid", name, "deployment_uuid", deployment)
}

func (c *call) deployTag(value any, force bool, cancel deployqueue.Cancel) (*response, error) {
	tag, ok := value.(string)
	if !ok {
		return c.fail("tag must be a string.")
	}
	if c.args.Get("pull_request_id") != nil {
		return c.fail("pull_request_id cannot be used with tag.")
	}
	if refused, err := c.ensureConfirmed("deploy by tag"); refused != nil || err != nil {
		return refused, err
	}
	result, refused := c.callAPI(http.MethodPost, "deploy", nil, m("tag", tag, "force", force, "cancel_previous", string(cancel)))
	if refused != "" {
		return c.fail(refused, "tag", tag)
	}
	context := m("tag", tag, "status", result.status)
	if result.status >= 400 {
		return c.failWith(result.message(), context)
	}
	if err := c.write(func(u *apiwrite.Unit) error {
		return u.Audit("mcp.deploy", m("team_id", c.p.TeamID, "tag", tag, "force_rebuild", force))
	}); err != nil {
		return nil, err
	}
	list := func(key string) any {
		if value := result.body.Get(key); value != nil {
			return value
		}
		return []any{}
	}
	return c.succeed(m("ok", true, "tag", tag, "force", force, "messages", list("message"), "deployments", list("details")), context)
}

func cancelDeployment(c *call) (*response, error) {
	uuid, refused, err := c.uuidOf("uuid")
	if refused != nil || err != nil {
		return refused, err
	}
	found, status := false, ""
	if err := c.write(func(u *apiwrite.Unit) error {
		deployment, err := models.Load[models.ApplicationDeploymentQueue](u.Ctx, "deployment_uuid=$1", uuid)
		if err != nil || deployment == nil {
			return err
		}
		app, err := deployqueue.Application(u, deployment, true)
		if err != nil || app == nil {
			return err
		}
		var project, environment string
		var team int64
		if err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.uuid,e.uuid,p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", app.Raw("environment_id")).
			Scan(&project, &environment, &team); err != nil {
			return err
		}
		if found = team == c.p.TeamID && c.sees(project, environment, app.UUID()); !found {
			return nil
		}
		if cancelled, err := deployqueue.MarkCancelled(u, deployment); err != nil {
			return err
		} else if !cancelled {
			status = deployment.Status
			return nil
		}
		return c.finishCancel(u, deployment, app)
	}); err != nil {
		return nil, err
	}
	switch {
	case !found:
		return c.missing("Deployment", uuid)
	case status != "":
		return c.fail("Deployment cannot be cancelled. Current status: "+status, "resource_uuid", uuid)
	}
	return c.success(c.respond(m("ok", true, "message", "Deployment cancelled successfully.", "deployment_uuid", uuid, "status", deployqueue.Cancelled), nil, nil), "resource_uuid", uuid)
}

func (c *call) finishCancel(u *apiwrite.Unit, deployment *models.ApplicationDeploymentQueue, app *apiwrite.Record) error {
	var server *int64
	if owned, err := models.Exists[models.Server](u.Ctx, "id=$1 AND team_id=$2", deployment.ServerID, c.p.TeamID); err != nil {
		return err
	} else if owned {
		server = deployment.ServerID
	}
	// The deployment is cancelled now. Its container must go also when the client disconnects.
	if err := u.Detach(); err != nil {
		return err
	}
	err := deployqueue.LogOf(deployment).Add(u, deployqueue.Entry{Text: "Deployment cancelled by user via MCP.", Error: true})
	if err == nil {
		err = deployqueue.CleanUpCancelled(u, deployment, c.p.TeamID)
	}
	if err != nil {
		log.Printf("cannot clean up cancelled deployment %d", deployment.ID)
		if err := u.Restart(); err != nil {
			return err
		}
	}
	if err := u.Audit("mcp.deployment.cancelled", m("team_id", c.p.TeamID, "deployment_uuid", deployment.DeploymentUUID,
		"application_id", deployment.ApplicationID, "server_id", deployment.ServerID)); err != nil {
		return err
	}
	return deployqueue.AdvanceAfterCancel(u, app, server)
}
