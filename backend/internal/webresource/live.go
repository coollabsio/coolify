package webresource

import (
	"slices"
	"strconv"
	"strings"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/databaseops"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webplace"
)

// Live is ResourceLive::props(): the state of the frame that changes without a page load.
func Live(p *Page) (inertia.Props, error) {
	status, err := p.status()
	if err != nil {
		return nil, err
	}
	progress, err := p.stopProgress()
	if err != nil {
		return nil, err
	}
	starred, err := p.starred()
	if err != nil {
		return nil, err
	}
	var limit any
	if p.stoppedAfterRestartLimit() {
		limit = inertia.P("count", max(apiwrite.Int(p.Record.Raw("restart_count")), apiwrite.Int(p.Record.Raw("max_restart_count"))))
	}
	checker, err := p.checker(status)
	if err != nil {
		return nil, err
	}
	props := inertia.P("status", status, "stopProgress", progress, "starred", starred, "restartLimit", limit, "checker", checker)
	more := p.applicationLive
	switch p.Type {
	case "database":
		more = p.databaseLive
	case "service":
		more = p.serviceLive
	}
	own, err := more(status)
	return append(props, own...), err
}

func (p *Page) stoppedAfterRestartLimit() bool {
	return p.Type == "application" && strings.HasPrefix(p.Record.Text("status"), "exited") && p.Record.Raw("container_present") == true &&
		p.Record.Raw("restart_limit_reached") == true
}

func (p *Page) applicationLive(status string) (inertia.Props, error) {
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	link, err := p.configLink()
	if err != nil {
		return nil, err
	}
	name, err := p.containerName(host)
	if err != nil {
		return nil, err
	}
	links, err := p.applicationLinks()
	if err != nil {
		return nil, err
	}
	deploying, err := p.Unit.Exists("application_deployment_queues WHERE application_id=$1 AND status IN ('in_progress','queued')", strconv.FormatInt(p.Record.ID(), 10))
	if err != nil {
		return nil, err
	}
	extra, err := p.extraHosts()
	if err != nil {
		return nil, err
	}
	var warning any
	switch {
	case host == nil || !host.Functional || slices.ContainsFunc(extra, func(h extraHost) bool { return !h.Functional }):
		warning = "One or more servers are unreachable or misconfigured."
	case len(extra) > 0 && strings.Contains(status, "degraded"):
		warning = "Application is in degraded state across multiple servers."
	}
	gate, err := p.imageScanGate()
	if err != nil {
		return nil, err
	}
	return inertia.P(
		"buildPack", p.Record.Raw("build_pack"),
		"isSwarm", host != nil && host.Swarm,
		"needsComposeFile", p.Record.Text("build_pack") == "dockercompose" && p.Record.Raw("docker_compose_raw") == nil && link == nil,
		"containerPresent", p.Record.Raw("container_present") != false,
		"containerName", name,
		"stoppedAfterRestartLimit", p.stoppedAfterRestartLimit(),
		"isArchiveSource", apiwrite.Bool(p.Record.Raw("is_archive_source")),
		"links", links,
		"deploying", deploying,
		"serverWarning", warning,
		"imageScanGate", gate), nil
}

// containerName is Application::statusContainerName().
func (p *Page) containerName(host *Host) (string, error) {
	replicas := apiwrite.Int(p.Record.Raw("replicas"))
	if replicas <= 1 || host == nil {
		return "Container", nil
	}
	app, err := p.app()
	if err != nil {
		return "", err
	}
	if reason, err := app.ReplicasUnavailable(); err != nil || reason != "" {
		return "Container", err
	}
	return "Replicas (" + strconv.FormatInt(replicas, 10) + ")", nil
}

func (p *Page) imageScanGate() (any, error) {
	enabled, err := p.setting("is_image_scan_enabled")
	if err != nil || !apiwrite.Bool(enabled) {
		return nil, err
	}
	deployment, err := webplace.First(p.Unit, "application_deployment_queue", "id DESC", "application_id=$1 AND pull_request_id=0", strconv.FormatInt(p.Record.ID(), 10))
	if err != nil || deployment == nil {
		return nil, err
	}
	result, _ := deployment.Get("scan_gate_result").(*apiwrite.Map)
	blocked := apiwrite.Bool(result.Get("blocked"))
	if !blocked && !phpvalue.Filled(apiwrite.String(result.Get("error"))) {
		return nil, nil
	}
	var action any
	if blocked {
		stored, _ := result.Get("action").(*apiwrite.Map)
		sentence := apiwrite.String(stored.Get("sentence"))
		if !phpvalue.Filled(sentence) {
			if sentence, err = apivulnerabilities.GateAction(p.Unit, p.Record.ID(), deployment.ID()); err != nil {
				return nil, err
			}
		}
		if sentence != "" {
			action = sentence
		}
	}
	return inertia.P("result", result, "action", action, "vulnerabilitiesUrl", p.Link("vulnerabilities"),
		"deploymentUrl", p.Link("deployment.show", "deployment_uuid", deployment.Text("deployment_uuid"))), nil
}

func (p *Page) runningActivity() (id any, err error) {
	found, running, err := databaseops.RunningActivity(p.Unit, p.Record.UUID())
	if running {
		id = found
	}
	return id, err
}

func (p *Page) databaseLive(string) (inertia.Props, error) {
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	activity, err := p.runningActivity()
	return inertia.P("serverStatus", host != nil && host.Functional, "isDeploymentProgress", activity != nil, "runningActivityId", activity), err
}

func (p *Page) serviceLive(string) (inertia.Props, error) {
	missing, err := p.missingVariables()
	if err != nil {
		return nil, err
	}
	activity, err := p.runningActivity()
	if err != nil {
		return nil, err
	}
	links, err := p.serviceLinks()
	return inertia.P("isDeployable", len(missing) == 0, "isDeploymentProgress", activity != nil, "runningActivityId", activity, "links", links), err
}

// missingVariables are the keys of missingRequiredEnvironmentVariables().
func (p *Page) missingVariables() ([]string, error) {
	rows, err := p.Unit.List("environment_variable", "ctid", "resourceable_type=$1 AND resourceable_id=$2 AND is_required", p.Record.Model.Class, p.Record.ID())
	if err != nil || len(rows) == 0 {
		return []string{}, err
	}
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	keys := []string{}
	for _, row := range rows {
		value, err := owner.RealValue(row, envvars.Everything)
		if err != nil {
			return nil, err
		}
		if value == nil || *value == "" {
			keys = append(keys, row.Text("key"))
		}
	}
	return keys, nil
}

// stopProgress is StopProgress::of() with the seconds that are left.
func (p *Page) stopProgress() (any, error) {
	stored, err := p.App.Cached(p, "stop-progress:"+p.Record.Model.Class+":"+strconv.FormatInt(p.Record.ID(), 10))
	if err != nil || stored == "" {
		return nil, err
	}
	value, err := phpserialize.FromCache(stored)
	if err != nil {
		return nil, err
	}
	number := func(key string) int64 {
		n, _ := value.Get(key).Integer()
		return n
	}
	started, timeout := number("started_at"), number("timeout")
	return inertia.P("timeout", timeout, "secondsLeft", max(0, timeout-(p.Unit.Now().Unix()-started)), "startedAt", started), nil
}

func (p *Page) starred() (bool, error) {
	return p.Unit.Exists("stars WHERE user_id=$1 AND starrable_type=$2 AND starrable_id=$3", p.User.ID, p.Record.Model.Class, p.Record.ID())
}

// Keys of changes that a member without viewSensitive does not see: Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES and
// the files.
var hiddenChanges = []string{
	"install_command", "build_command", "start_command", "pre_deployment_command", "post_deployment_command", "health_check_command",
	"health_check_response_text", "custom_docker_run_options", "custom_docker_build_options", "docker_compose_custom_start_command",
	"docker_compose_custom_build_command", "custom_nginx_configuration", "docker_compose_raw", "dockerfile", "custom_labels",
	"git_repository", // The address can have a token.
}

func (p *Page) checker(status string) (inertia.Props, error) {
	missing, changed, hash := []string{}, false, any(nil)
	diff := any([]any{})
	var err error
	if p.Type == "service" {
		if missing, err = p.missingVariables(); err != nil {
			return nil, err
		}
	}
	var pending application.Change
	if p.Type == "application" {
		pending, err = application.PendingChange(p.Unit, p.Record)
		changed = pending.Changed()
	} else {
		changed, err = p.configurationChanged(false)
	}
	if err != nil {
		return nil, err
	}
	exited := strings.HasPrefix(status, "exited") || p.Type == "service" && strings.Contains(status, "exited")
	show := changed && p.Record.Raw("config_hash") != nil && !exited
	switch {
	case show && p.Type == "application":
		app, err := p.app()
		if err != nil {
			return nil, err
		}
		if hash, err = app.ConfigurationHash(); err != nil {
			return nil, err
		}
		shown := pending.Map()
		if !p.Place.Allows("read:sensitive") {
			changes, _ := shown.Get("changes").([]any)
			for _, change := range changes {
				redactChange(change.(*apiwrite.Map))
			}
		}
		diff = shown
	case show:
		hash = md5Text(p.Record.Text("config_hash"))
	}
	return inertia.P("missingVariables", missing, "show", show, "hash", hash, "diff", diff, "canRestart", p.Type == "application" && p.Place.Allows("deploy")), nil
}

func redactChange(change *apiwrite.Map) {
	key := change.Get("key").(string)
	if change.Get("section") != "environment" && !slices.Contains(hiddenChanges, key[strings.LastIndex(key, ".")+1:]) {
		return
	}
	for _, side := range []string{"old", "new"} {
		if change.Get(side+"_display_value") != "-" {
			change.Set(side+"_display_value", "••••••••")
		}
		change.Set(side+"_full_value", nil)
	}
	change.Set("expandable", false)
	var summary any
	if change.Get("type") == "changed" {
		summary = "Changed"
	}
	change.Set("display_summary", summary)
}
