package tasks

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"app/handlers/web/support"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(webresource.Section{Routes: []string{"project.application.scheduled-tasks.show", "project.service.scheduled-tasks.show"}, Component: "ScheduledTasks", Props: tasksProps})
	types := []string{"application", "service"}
	webresource.AddAction(types, "scheduled-tasks.add", webresource.Action("update", Store))
	webresource.AddAction(types, "scheduled-tasks.update", TaskAction("update", Update))
	webresource.AddAction(types, "scheduled-tasks.toggle", TaskAction("update", Toggle))
	webresource.AddAction(types, "scheduled-tasks.execute", TaskAction("update", Execute))
	webresource.AddAction(types, "scheduled-tasks.delete", TaskAction("delete", Delete))
	webresource.AddAction(types, "scheduled-tasks.executions", TaskAction("view", Executions))
	webresource.AddAction(types, "scheduled-tasks.download", TaskAction("update", DownloadLog))
}

// Open keeps the links to a task working, for example those in mails. The page checks the access.
func Open(kind string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var parameters []string
		for _, name := range []string{"project_uuid", "environment_uuid", kind + "_uuid"} {
			parameters = append(parameters, name, c.Params[name])
		}
		return c.Redirect(c.RouteURL("project."+kind+".scheduled-tasks.show", parameters...) + "?task_uuid=" + url.QueryEscape(c.Params["task_uuid"])), nil
	}
}

const hiddenFromMembers = "Hidden (only admins can view)"

// TaskAction finds the task of the route on the resource of the route, before it checks the ability on the resource. The
// policy of a task asks for the same access.
func TaskAction(ability string, run func(p *webresource.Page, task *apiwrite.Record) (*webauth.Response, error)) webauth.Handler {
	return webresource.Action("", func(p *webresource.Page) (*webauth.Response, error) {
		task, err := findTask(p, p.Params["task_uuid"])
		if err != nil {
			return nil, err
		}
		if err := p.Authorize(ability); err != nil {
			return nil, err
		}
		return run(p, task)
	})
}

func findTask(p *webresource.Page, uuid string) (*apiwrite.Record, error) {
	list, err := p.Unit.List("scheduled_task", "name", p.Type+"_id=$1 AND uuid=$2", p.Record.ID(), uuid)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, webauth.Missing("ScheduledTask")
	}
	return list[0], nil
}

func tasksProps(p *webresource.Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	remove, err := p.Can("delete")
	if err != nil {
		return nil, err
	}
	var open any
	if uuid := p.Query("task_uuid"); uuid != "" {
		if err := p.Authorize("view"); err != nil {
			return nil, err
		}
		task, err := findTask(p, uuid)
		if err != nil {
			return nil, err
		}
		open = task.UUID()
	}
	list, err := p.Unit.List("scheduled_task", "name", p.Type+"_id=$1", p.Record.ID())
	if err != nil {
		return nil, err
	}
	tasks := []inertia.Props{}
	for _, task := range list {
		logs, err := p.Unit.List("scheduled_task_execution", "created_at DESC LIMIT 1", "scheduled_task_id=$1", task.ID())
		if err != nil {
			return nil, err
		}
		var status any
		if len(logs) > 0 {
			status = logs[0].Get("status")
		}
		command, timeout, shell := any(hiddenFromMembers), task.Get("timeout"), task.Get("use_shell")
		if update {
			command = task.Get("command")
		}
		if timeout == nil {
			timeout = 300
		}
		if shell == nil {
			shell = true
		}
		tasks = append(tasks, inertia.P("uuid", task.UUID(), "name", task.Get("name"), "enabled", apiwrite.Bool(task.Get("enabled")), "disabledReason", task.Get("disabled_reason"),
			"command", command, "frequency", task.Get("frequency"), "container", task.Get("container"), "timeout", timeout, "useShell", shell, "status", status))
	}
	status, err := p.Status()
	if err != nil {
		return nil, err
	}
	running := strings.HasPrefix(status, "running") || p.Type == "service" && strings.Contains(status, "running")
	containers, err := taskContainers(p)
	if err != nil {
		return nil, err
	}
	zone, err := serverZone(p)
	if err != nil {
		return nil, err
	}
	return inertia.P("type", p.Type, "canUpdate", update, "canDelete", remove, "isRunning", running, "containerNames", containers, "serverTimezone", zone,
		"openTask", open, "logLinesPerPage", 100, "tasks", tasks,
		"urls", inertia.P("add", p.Link("scheduled-tasks.add"), "task", p.Link("scheduled-tasks.update", "task_uuid", "__TASK__"))), nil
}

// serverZone is getServerTimezone() of the server of the resource.
func serverZone(p *webresource.Page) (string, error) {
	server, err := support.Of(p).Server(p.Unit)
	if err != nil {
		return "", err
	}
	zone, err := support.Timezone(p.Unit, server)
	if zone == "" {
		zone = "UTC"
	}
	return zone, err
}

// taskContainers are the containers that a task can run in, when the resource has more than one.
func taskContainers(p *webresource.Page) ([]string, error) {
	names := []string{}
	if p.Type == "application" {
		if p.Record.Text("build_pack") != "dockercompose" {
			return names, nil
		}
		document, err := compose.ParseDocument(p.Record.Text("docker_compose_raw"))
		array, _ := document.(*php.Array)
		if err != nil || array == nil {
			return names, nil
		}
		if services, _ := array.Get("services").(*php.Array); services != nil {
			for _, key := range services.Keys() {
				names = append(names, apiwrite.String(key))
			}
		}
		return names, nil
	}
	for _, kind := range []string{"service_application", "service_database"} {
		list, err := p.Unit.List(kind, "id", "service_id=$1", p.Record.ID())
		if err != nil {
			return nil, err
		}
		for _, part := range list {
			names = append(names, part.Text("name"))
		}
	}
	return names, nil
}

func invalidCron(p *webresource.Page) (*webauth.Response, error) {
	return webresource.Error(p.Context, "Invalid Cron / Human expression.")
}

func auditTask(p *webresource.Page, action string, task *apiwrite.Record, more ...any) error {
	return p.Unit.Audit("ui.scheduled_task."+action, apiwrite.M(append([]any{"team_id", p.TeamID, "scheduled_task_uuid", task.UUID(), "scheduled_task_name", task.Get("name"),
		"resource_type", p.Type, "resource_uuid", p.Record.UUID(), "resource_name", p.Record.Get("name")}, more...)...))
}

func Store(p *webresource.Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(apiwrite.Messages{"attributes.useShell": "run in a shell"}, apiwrite.F("name", "required|string"), apiwrite.F("command", "required|string"),
		apiwrite.F("frequency", "required|string"), apiwrite.F("container", "nullable|string"), apiwrite.F("timeout", "required|integer|min:60|max:36000"), apiwrite.F("useShell", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !apiwrite.ValidateCron(in.Text("frequency")) {
		return invalidCron(p)
	}
	task, err := p.Unit.Create("scheduled_task", apiwrite.M("name", in.Text("name"), "command", in.Text("command"), "frequency", in.Text("frequency"), "container", in.Text("container"),
		"timeout", apiwrite.Int(in.Get("timeout")), "use_shell", in.Boolean("useShell", true), "team_id", p.TeamID, p.Type+"_id", p.Record.ID()))
	if err != nil {
		return nil, err
	}
	if err := auditTask(p, "created", task); err != nil {
		return nil, err
	}
	return support.Answer(p.Context, inertia.P("saved", true), support.Success("Scheduled task added."))
}

// saveTask is UpdateScheduledTask.
func saveTask(p *webresource.Page, task *apiwrite.Record, values *apiwrite.Map) error {
	for _, field := range values.Keys() {
		if err := task.Set(field, values.Get(field)); err != nil {
			return err
		}
	}
	changed := task.ChangedFields()
	if err := p.Unit.Save(task); err != nil || len(changed) == 0 {
		return err
	}
	return auditTask(p, "updated", task, "changed_fields", changed)
}

func Update(p *webresource.Page, task *apiwrite.Record) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("isEnabled", "boolean"), apiwrite.F("name", "string|required"), apiwrite.F("command", "string|required"), apiwrite.F("frequency", "string|required"),
		apiwrite.F("container", "string|nullable"), apiwrite.F("timeout", "integer|required|min:60|max:36000"), apiwrite.F("useShell", "boolean"))
	if err != nil {
		return nil, err
	}
	if !apiwrite.ValidateCron(in.Text("frequency")) {
		return invalidCron(p)
	}
	text := func(field string) string { return php.TrimSpace(in.Text(field)) }
	err = saveTask(p, task, apiwrite.M("enabled", in.Boolean("isEnabled", false), "name", text("name"), "command", text("command"), "frequency", text("frequency"), "container", text("container"),
		"timeout", apiwrite.Int(in.Get("timeout")), "use_shell", in.Boolean("useShell", false)))
	if err != nil {
		return nil, err
	}
	return support.Answer(p.Context, inertia.P("saved", true), support.Success("Scheduled task updated."))
}

func Toggle(p *webresource.Page, task *apiwrite.Record) (*webauth.Response, error) {
	enabled, text := !apiwrite.Bool(task.Get("enabled")), "Scheduled task disabled."
	if enabled {
		text = "Scheduled task enabled."
	}
	if err := saveTask(p, task, apiwrite.M("enabled", enabled)); err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, text)
}

func Execute(p *webresource.Page, task *apiwrite.Record) (*webauth.Response, error) {
	p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\ScheduledTaskJob`, Args: handoff.Args{"task": handoff.Model("ScheduledTask", task.ID())}})
	if err := p.Unit.Audit("ui.scheduled_task.executed", apiwrite.M("team_id", p.TeamID, "resource_uuid", p.Record.UUID(), "resource_name", p.Record.Get("name"),
		"scheduled_task_uuid", task.UUID(), "scheduled_task_name", task.Get("name"))); err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, "Scheduled task executed.")
}

func Delete(p *webresource.Page, task *apiwrite.Record) (*webauth.Response, error) {
	if err := p.Unit.Delete(task); err != nil {
		return nil, err
	}
	if err := auditTask(p, "deleted", task); err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Scheduled task deleted.")))
}

// lastExecutions are the executions that the page lists.
func lastExecutions(p *webresource.Page, task *apiwrite.Record) ([]*apiwrite.Record, error) {
	return p.Unit.List("scheduled_task_execution", "created_at DESC LIMIT 20", "scheduled_task_id=$1", task.ID())
}

func Executions(p *webresource.Page, task *apiwrite.Record) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("selected", "nullable|integer"))
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	zone, err := serverZone(p)
	if err != nil {
		return nil, err
	}
	list, err := lastExecutions(p, task)
	if err != nil {
		return nil, err
	}
	now, executions := p.App.Now(), []inertia.Props{}
	for _, execution := range list {
		created, _ := support.TimeOf(execution, "created_at")
		// PHP reads a missing end as now.
		var duration any
		finished, ended := support.TimeOf(execution, "finished_at")
		if ended {
			duration = phptime.Duration(created, finished)
		} else {
			finished = now
		}
		executions = append(executions, inertia.P("id", execution.ID(), "status", execution.Get("status"), "createdAt", phptime.InServerZone(created, zone), "duration", duration,
			"finishedAgo", phptime.Ago(finished, now), "hasOutput", execution.Text("message") != ""))
	}
	var selected any
	if !apiwrite.Blank(in.Get("selected")) {
		found, err := p.Unit.List("scheduled_task_execution", "id", "scheduled_task_id=$1 AND id=$2", task.ID(), apiwrite.Int(in.Get("selected")))
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			message, lines := found[0].Text("message"), []string{hiddenFromMembers}
			switch {
			case update && (message == "" || message == "0"):
				lines = []string{"Waiting for task output..."}
			case update:
				lines = strings.Split(message, "\n")
			}
			selected = inertia.P("id", found[0].ID(), "status", found[0].Get("status"), "lines", lines, "hasOutput", update && message != "")
		}
	}
	return p.JSON(http.StatusOK, inertia.P("canReadOutput", update, "executions", executions, "selected", selected))
}

func DownloadLog(p *webresource.Page, task *apiwrite.Record) (*webauth.Response, error) {
	list, err := lastExecutions(p, task)
	if err != nil {
		return nil, err
	}
	id, _ := strconv.ParseInt(p.Params["execution_id"], 10, 64)
	i := slices.IndexFunc(list, func(execution *apiwrite.Record) bool { return execution.ID() == id })
	if i < 0 {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	message := list[i].Text("message")
	return &webauth.Response{Status: http.StatusOK, Body: []byte(message), Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"no-cache, private"},
		"Content-Disposition": {"attachment; filename=task-execution-" + strconv.FormatInt(id, 10) + ".log"}}}, nil
}
