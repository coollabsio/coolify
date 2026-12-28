// Package tasks serves the scheduled tasks of an application or a service.
package tasks

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// ScheduledTasks is the section with the scheduled tasks of an application or a service.
var ScheduledTasks = resources.Section{Component: "ScheduledTasks", Props: tasksProps}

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
func TaskAction(ability string, run func(p *resources.Page, task *models.ScheduledTask) (*webauth.Response, error)) webauth.Handler {
	return resources.Action("", func(p *resources.Page) (*webauth.Response, error) {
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

func findTask(p *resources.Page, uuid string) (*models.ScheduledTask, error) {
	task, err := models.First[models.ScheduledTask](p.Unit.Ctx, "name", p.Type+"_id=$1 AND uuid=$2", p.Record.ID(), uuid)
	if err == nil && task == nil {
		err = webauth.Missing("ScheduledTask")
	}
	return task, err
}

func tasksProps(p *resources.Page) (inertia.Props, error) {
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
		open = task.UUID
	}
	list, err := models.List[models.ScheduledTask](p.Unit.Ctx, "name", p.Type+"_id=$1", p.Record.ID())
	if err != nil {
		return nil, err
	}
	tasks := []inertia.Props{}
	for _, task := range list {
		last, err := models.First[models.ScheduledTaskExecution](p.Unit.Ctx, "created_at DESC", "scheduled_task_id=$1", task.ID)
		if err != nil {
			return nil, err
		}
		var status any
		if last != nil {
			status = last.Status
		}
		command := hiddenFromMembers
		if update {
			command = task.Command
		}
		tasks = append(tasks, inertia.P("uuid", task.UUID, "name", task.Name, "enabled", task.Enabled, "disabledReason", task.DisabledReason,
			"command", command, "frequency", task.Frequency, "container", task.Container, "timeout", task.Timeout, "useShell", task.UseShell, "status", status))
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
func serverZone(p *resources.Page) (string, error) {
	server, err := resourcepage.Of(p).Server(p.Unit)
	if err != nil {
		return "", err
	}
	zone, err := resourcepage.Timezone(p.Unit, server)
	if zone == "" {
		zone = "UTC"
	}
	return zone, err
}

// taskContainers are the containers that a task can run in, when the resource has more than one.
func taskContainers(p *resources.Page) ([]string, error) {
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

func invalidCron(p *resources.Page) (*webauth.Response, error) {
	return resources.Error(p.Context, "Invalid Cron / Human expression.")
}

func auditTask(p *resources.Page, action string, task *models.ScheduledTask, more ...any) error {
	return p.Unit.Audit("ui.scheduled_task."+action, apiwrite.M(append([]any{"team_id", p.TeamID, "scheduled_task_uuid", task.UUID, "scheduled_task_name", task.Name,
		"resource_type", p.Type, "resource_uuid", p.Record.UUID(), "resource_name", p.Record.Get("name")}, more...)...))
}

func Store(p *resources.Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(apiwrite.Messages{"attributes.useShell": "run in a shell"}, apiwrite.F("name", "required|string"), apiwrite.F("command", "required|string"),
		apiwrite.F("frequency", "required|string"), apiwrite.F("container", "nullable|string"), apiwrite.F("timeout", "required|integer|min:60|max:36000"), apiwrite.F("useShell", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !apiwrite.ValidateCron(in.Text("frequency")) {
		return invalidCron(p)
	}
	task, err := models.Create[models.ScheduledTask](p.Unit.Ctx, apiwrite.M("name", in.Text("name"), "command", in.Text("command"), "frequency", in.Text("frequency"), "container", in.Text("container"),
		"timeout", apiwrite.Int(in.Get("timeout")), "use_shell", in.Boolean("useShell", true), "team_id", p.TeamID, p.Type+"_id", p.Record.ID()))
	if err != nil {
		return nil, err
	}
	if err := auditTask(p, "created", task); err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Scheduled task added."))
}

// saveTask is UpdateScheduledTask.
func saveTask(p *resources.Page, task *models.ScheduledTask, values *apiwrite.Map) error {
	record, err := models.Record(p.Unit.Ctx, task)
	if err != nil {
		return err
	}
	if err := record.Fill(values); err != nil {
		return err
	}
	changed := record.ChangedFields()
	if err := p.Unit.Save(record); err != nil || len(changed) == 0 {
		return err
	}
	return auditTask(p, "updated", task, "changed_fields", changed)
}

func Update(p *resources.Page, task *models.ScheduledTask) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("isEnabled", "boolean"), apiwrite.F("name", "string|required"), apiwrite.F("command", "string|required"), apiwrite.F("frequency", "string|required"),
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
	return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Scheduled task updated."))
}

func Toggle(p *resources.Page, task *models.ScheduledTask) (*webauth.Response, error) {
	enabled, text := !task.Enabled, "Scheduled task disabled."
	if enabled {
		text = "Scheduled task enabled."
	}
	if err := saveTask(p, task, apiwrite.M("enabled", enabled)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, text)
}

func Execute(p *resources.Page, task *models.ScheduledTask) (*webauth.Response, error) {
	p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\ScheduledTaskJob`, Args: handoff.Args{"task": handoff.Model("ScheduledTask", task.ID)}})
	if err := p.Unit.Audit("ui.scheduled_task.executed", apiwrite.M("team_id", p.TeamID, "resource_uuid", p.Record.UUID(), "resource_name", p.Record.Get("name"),
		"scheduled_task_uuid", task.UUID, "scheduled_task_name", task.Name)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Scheduled task executed.")
}

func Delete(p *resources.Page, task *models.ScheduledTask) (*webauth.Response, error) {
	if err := models.Delete(p.Unit.Ctx, task); err != nil {
		return nil, err
	}
	if err := auditTask(p, "deleted", task); err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Scheduled task deleted.")))
}

// lastExecutions are the executions that the page lists, with the last one first.
func lastExecutions(p *resources.Page, task *models.ScheduledTask) ([]*models.ScheduledTaskExecution, error) {
	return models.List[models.ScheduledTaskExecution](p.Unit.Ctx, "created_at DESC LIMIT 20", "scheduled_task_id=$1", task.ID)
}

func Executions(p *resources.Page, task *models.ScheduledTask) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("selected", "nullable|integer"))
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
		var created time.Time
		if execution.CreatedAt != nil {
			created = *execution.CreatedAt
		}
		// PHP reads a missing end as now.
		var duration any
		finished := now
		if execution.FinishedAt != nil {
			finished = *execution.FinishedAt
			duration = phptime.Duration(created, finished)
		}
		executions = append(executions, inertia.P("id", execution.ID, "status", execution.Status, "createdAt", phptime.InServerZone(created, zone), "duration", duration,
			"finishedAgo", phptime.Ago(finished, now), "hasOutput", phpvalue.OrEmpty(execution.Message) != ""))
	}
	var selected any
	if !apiwrite.Blank(in.Get("selected")) {
		found, err := models.First[models.ScheduledTaskExecution](p.Unit.Ctx, "", "scheduled_task_id=$1 AND id=$2", task.ID, apiwrite.Int(in.Get("selected")))
		if err != nil {
			return nil, err
		}
		if found != nil {
			message, lines := phpvalue.OrEmpty(found.Message), []string{hiddenFromMembers}
			switch {
			case update && (message == "" || message == "0"):
				lines = []string{"Waiting for task output..."}
			case update:
				lines = strings.Split(message, "\n")
			}
			selected = inertia.P("id", found.ID, "status", found.Status, "lines", lines, "hasOutput", update && message != "")
		}
	}
	return p.JSON(http.StatusOK, inertia.P("canReadOutput", update, "executions", executions, "selected", selected))
}

func DownloadLog(p *resources.Page, task *models.ScheduledTask) (*webauth.Response, error) {
	list, err := lastExecutions(p, task)
	if err != nil {
		return nil, err
	}
	id, _ := strconv.ParseInt(p.Params["execution_id"], 10, 64)
	i := slices.IndexFunc(list, func(execution *models.ScheduledTaskExecution) bool { return execution.ID == id })
	if i < 0 {
		return nil, &webauth.Abort{Status: http.StatusNotFound}
	}
	message := phpvalue.OrEmpty(list[i].Message)
	return &webauth.Response{Status: http.StatusOK, Body: []byte(message), Header: http.Header{"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"no-cache, private"},
		"Content-Disposition": {"attachment; filename=task-execution-" + strconv.FormatInt(id, 10) + ".log"}}}, nil
}
