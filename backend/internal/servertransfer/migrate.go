package servertransfer

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/outbound"
	"app/internal/remote"
	"app/internal/servers"
	"app/internal/serverstate"
)

// result is one line of the checks before a transfer. ok is nil when the check
// did not run.
type result struct {
	label   string
	ok      *bool
	message string
}

func check(label string, ok bool, message string) result {
	if ok {
		message = ""
	}
	return result{label, &ok, message}
}

func notChecked(label string) result {
	return result{"the checks on the target instance", nil, `They did not run, because "` + label + `" failed.`}
}

// Start is ServerTransferMigrator::start(). It runs the checks now, so the user
// sees problems at once, and then hands the transfer to the PHP job. The
// response is the 429 reply of the validation limit. A Problem is a transfer
// that did not start. After it, the server row has the log of the checks.
func Start(c *apiwrite.Call, server *apiwrite.Record, targetURL, targetToken string) (*apiwrite.Response, error) {
	u, id := c.Unit, server.ID()
	target, err := normalizeTarget(u, targetURL, c.AdvancedSettingsURL())
	if err != nil {
		return nil, err
	}
	token, err := normalizeToken(targetToken)
	if err != nil {
		return nil, err
	}
	if isRunning(u, server) {
		return nil, Problem("A transfer of this server is already running.")
	}
	// The SSH check logs in to the server like a validation, so it counts against the same limit.
	if reply, err := servers.ThrottleValidation(u, apiwrite.Int(server.Raw("team_id")), apiwrite.ServerIP(server)); reply != nil || err != nil {
		return reply, err
	}
	started := u.Now().Format(isoTime)
	log := []any{entry(u, "info", "Running checks before the transfer to "+target+".")}

	resources, err := servers.Resources(u, id, &c.P)
	if err != nil {
		return nil, err
	}
	sources, err := systemSources(u, resources)
	if err != nil {
		return nil, err
	}
	checks, err := migrationChecks(u, server)
	if err != nil {
		return nil, err
	}
	// No transaction stays open while the checks wait for other hosts.
	if err := u.Commit(); err != nil {
		return nil, err
	}
	reachable, err := sshCheck(u, id)
	if err != nil {
		return nil, err
	}
	onTarget, missing, err := targetChecks(c, server, sources, target, token)
	if err != nil {
		return nil, err
	}
	checks = append(append(checks, reachable), onTarget...)
	failed := []string{}
	for _, check := range checks {
		switch {
		case check.ok == nil:
			log = append(log, entry(u, "warning", "NOT CHECKED: "+check.label+". "+check.message))
		case *check.ok:
			log = append(log, entry(u, "success", "OK: "+check.label+"."))
		default:
			failed = append(failed, check.message)
			log = append(log, entry(u, "error", "FAILED: "+check.label+". "+check.message))
		}
	}
	notes, err := sharedProjectNotes(u, resources)
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		if missing[source.kind+"|"+source.uuid] {
			notes = append(notes, source.note())
		}
	}
	for _, note := range notes {
		log = append(log, entry(u, "info", note))
	}

	locked, err := lock(u, id)
	if err != nil {
		return nil, err
	}
	if len(failed) > 0 {
		problem := fmt.Sprintf("%d of %d checks failed: %s", len(failed), len(checks), strings.Join(failed, " "))
		log = append(log, entry(u, "error", fmt.Sprintf("The transfer did not start, because %d check(s) failed. Fix them, then transfer again.", len(failed))))
		if err := writeMigration(u, locked, apiwrite.M("status", "failed", "phase", "checks", "target_url", target, "started_at", started,
			"finished_at", u.Now().Format(isoTime), "error", problem, "log", log)); err != nil {
			return nil, err
		}
		if err := u.Commit(); err != nil {
			return nil, err
		}
		return nil, Problem(problem)
	}
	log = append(log, entry(u, "info", "All checks passed. The transfer is queued."))
	if isRunning(u, locked) {
		return nil, Problem("A transfer of this server is already running.")
	}
	if err := writeMigration(u, locked, apiwrite.M("status", "running", "target_url", target, "started_at", started, "log", log)); err != nil {
		return nil, err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\MigrateServerToInstanceJob`, Args: handoff.Args{"server": handoff.Model("Server", id), "targetUrl": target, "targetToken": token}})
	return nil, nil
}

func migrationChecks(u *apiwrite.Unit, server *apiwrite.Record) ([]result, error) {
	deployments := 0
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT COUNT(*) FROM application_deployment_queues WHERE server_id=$1 AND status IN ('queued','in_progress')", server.ID()).Scan(&deployments); err != nil {
		return nil, err
	}
	checks := []result{
		check("the server is not the Coolify host", server.ID() != 0, "The Coolify host (localhost) cannot be transferred between instances."),
		check("this instance manages the server", !apiwrite.TransferredAway(server), "This server was already transferred to another instance."),
		check("no deployment is queued or running on the server", deployments == 0,
			fmt.Sprintf("%d deployment(s) on this server are queued or running. Wait until they finish or cancel them, then transfer the server.", deployments)),
	}
	jobs, err := runningJobs(u, server.ID())
	for _, job := range jobs {
		checks = append(checks, check("no "+job.label+" is running on the server", job.count == 0,
			fmt.Sprintf("%d %s(s) on this server are running. Wait until they finish, then transfer the server.", job.count, job.label)))
	}
	return checks, err
}

func sshCheck(u *apiwrite.Unit, id int64) (result, error) {
	env, err := servers.Env(u)
	if err != nil {
		return result{}, err
	}
	server, err := serverstate.Load(u.Ctx, env.DB, id)
	if err != nil {
		return result{}, err
	}
	problem, err := env.ValidateConnection(u.Ctx, server)
	return check("this instance can connect to the server over SSH", problem == "",
		"This instance cannot connect to the server over SSH: "+strings.TrimRight(problem, ". ")+". Fix the connection, then transfer again."), err
}

// targetChecks asks the target whether it accepts the token and can import the
// server. missing has the system-wide sources that the target does not have.
func targetChecks(c *apiwrite.Call, server *apiwrite.Record, sources []*source, target, token string) ([]result, map[string]bool, error) {
	query := []string{}
	add := func(key, value string) {
		query = append(query, strings.ReplaceAll(url.QueryEscape(key), "+", "%20")+"="+strings.ReplaceAll(url.QueryEscape(value), "+", "%20"))
	}
	add("server_uuid", server.UUID())
	add("ip", apiwrite.ServerIP(server))
	add("port", apiwrite.String(server.Get("port")))
	add("schema_version", strconv.Itoa(SchemaVersion))
	for _, kind := range []string{"github", "gitlab"} {
		i := 0
		for _, source := range sources {
			if source.kind == kind {
				add(fmt.Sprintf("system_%s_apps[%d]", kind, i), source.uuid)
				i++
			}
		}
	}
	request := targetRequest("GET", target+"/api/v1/servers/import/check?"+strings.Join(query, "&"), token, 15*time.Second)
	reach := "the target instance at " + remote.Redact(target, nil, nil) + " can be reached"
	response, err := c.HTTP.Do(c.Ctx, request)
	if err != nil {
		if c.Ctx.Err() != nil {
			return nil, nil, c.Ctx.Err()
		}
		if lost, ok := errors.AsType[*outbound.ConnectionError](err); ok {
			return []result{check(reach, false, "This instance cannot reach the target instance: "+remote.Redact(lost.Message, nil, nil)), notChecked(reach)}, nil, nil
		}
		return nil, nil, Problem(err.Error()) // The address rules refuse the host.
	}
	decoded, _ := apiwrite.Decode(response.Body)
	body, _ := decoded.(*apiwrite.Map)
	if body == nil {
		body = apiwrite.M()
	}
	message, err := text(body.Get("message"))
	if err != nil {
		return nil, nil, err
	}
	if !apiwrite.Bool(body.Get("message")) {
		message = "no details"
	}
	message = remote.Redact(message, nil, nil)

	checks := []result{check(reach, true, "")}
	// An unknown route answers 404 before the token is checked, so this check comes first.
	for _, gate := range []struct {
		status         int
		label, problem string
	}{
		{404, "the target instance supports server transfer", "The target instance does not support server transfer. Upgrade it to Coolify " + os.Getenv("COOLIFY_VERSION") + " or newer."},
		{401, "the target instance accepts the API token", "The target instance does not accept the API token. Create a new token on the target instance and paste it here."},
		{403, "the API token can create servers on the target instance", "Use a token with the root permission, or the write and deploy permissions, from an admin or owner. Target response: " + message},
	} {
		checks = append(checks, check(gate.label, response.Status != gate.status, gate.problem))
		if response.Status == gate.status {
			return append(checks, notChecked(gate.label)), nil, nil
		}
	}

	missing := map[string]bool{}
	if list, ok := body.Get("missing_system_sources").(*apiwrite.Map); ok {
		for _, kind := range []string{"github", "gitlab"} {
			for _, uuid := range Values(list.Get(kind)) {
				if uuid, ok := uuid.(string); ok {
					missing[kind+"|"+uuid] = true
				}
			}
		}
	}
	answers := body.Get("checks")
	switch answers.(type) {
	case []any, *apiwrite.Map:
	default:
		answers = nil
	}
	if response.Status != 200 && response.Status != 422 || answers == nil {
		return append(checks, check("the target instance answered the checks", false, fmt.Sprintf("The target instance answered with HTTP %d: %s", response.Status, message))), missing, nil
	}
	for _, answer := range Values(answers) {
		fields, _ := answer.(*apiwrite.Map)
		if fields == nil {
			fields = apiwrite.M()
		}
		label := "unknown check"
		if fields.Has("label") {
			if label, err = text(fields.Get("label")); err != nil {
				return nil, nil, err
			}
		}
		problem, _ := fields.Get("message").(string)
		ok := apiwrite.Bool(fields.Get("ok"))
		checks = append(checks, result{"on the target: " + label, &ok, remote.Redact(problem, nil, nil)})
	}
	return checks, missing, nil
}

// targetRequest is a request to the API of the target instance.
func targetRequest(method, address, token string, timeout time.Duration) outbound.Request {
	request := outbound.Request{Method: method, URL: address, Token: token, Timeout: timeout, Redirects: outbound.NoRedirects,
		Header: map[string]string{"Accept": "application/json", "Content-Type": "application/json"}}
	if !localTarget(address) {
		request.Rule = &outbound.Rule{}
	}
	return request
}

// text is a (string) cast, which PHP refuses for an array.
func text(value any) (string, error) {
	switch value.(type) {
	case []any, *apiwrite.Map:
		return "", Problem("Array to string conversion")
	}
	return apiwrite.String(value), nil
}

// Values are the items of a decoded (array) cast.
func Values(value any) []any {
	switch v := value.(type) {
	case nil:
		return nil
	case []any:
		return v
	case *apiwrite.Map:
		list := []any{}
		for _, key := range v.Keys() {
			list = append(list, v.Get(key))
		}
		return list
	}
	return []any{value}
}
