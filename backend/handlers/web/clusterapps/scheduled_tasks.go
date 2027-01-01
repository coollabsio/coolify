package clusterapps

import (
	"net/http"
	"strconv"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/workload"
	"app/models"
)

const (
	scheduledTasksRoute        = "project.cluster-application.scheduled-tasks"
	scheduledStackTasksRoute   = "project.cluster-stack.scheduled-tasks"
	scheduledTaskHiddenCommand = "Hidden (only admins can view)"
)

func scheduledTaskZone(u *apiwrite.Unit) (string, error) {
	settings, err := models.First[models.InstanceSettings](u.Ctx, "", "id=0")
	if err != nil {
		return "", err
	}
	if settings == nil || settings.InstanceTimezone == "" {
		return "UTC", nil
	}
	return settings.InstanceTimezone, nil
}

func scheduledTaskOf(p *page) (*models.ScheduledTask, error) {
	task, err := models.First[models.ScheduledTask](p.unit.Ctx, "", "node_workload_id=$1 AND uuid=$2", p.workload.ID, p.Params["task_uuid"])
	if err == nil && task == nil {
		err = webauth.Missing("ScheduledTask")
	}
	return task, err
}

func scheduledTaskAudit(p *page, action string, task *models.ScheduledTask, more ...any) error {
	args := []any{
		"team_id", p.workload.TeamID, "scheduled_task_uuid", task.UUID, "scheduled_task_name", task.Name,
		"resource_type", kind, "resource_uuid", p.workload.UUID, "resource_name", p.workload.Name,
	}
	args = append(args, more...)
	return p.unit.Audit("ui.scheduled_task."+action, apiwrite.M(args...))
}

func scheduledTaskSave(p *page, task *models.ScheduledTask, values *apiwrite.Map) error {
	record, err := models.Record(p.unit.Ctx, task)
	if err != nil {
		return err
	}
	if err := record.Fill(values); err != nil {
		return err
	}
	changed := record.ChangedFields()
	if err := p.unit.Save(record); err != nil || len(changed) == 0 {
		return err
	}
	return scheduledTaskAudit(p, "updated", task, "changed_fields", changed)
}

func scheduledTaskListProps(p *page, taskUuid string) (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	deletes, err := p.may(clusternode.Delete)
	if err != nil {
		return nil, err
	}
	var open any
	if taskUuid != "" {
		visible, err := p.may(clusternode.Read)
		if err != nil {
			return nil, err
		}
		if !visible {
			return nil, webauth.Forbidden
		}
		task, err := models.First[models.ScheduledTask](p.unit.Ctx, "", "node_workload_id=$1 AND uuid=$2", p.workload.ID, taskUuid)
		if err != nil {
			return nil, err
		}
		if task == nil {
			return nil, webauth.Missing("ScheduledTask")
		}
		open = task.UUID
	}
	tasks, err := models.List[models.ScheduledTask](p.unit.Ctx, "name, id", "node_workload_id=$1", p.workload.ID)
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, task := range tasks {
		latest, err := models.First[models.ScheduledTaskExecution](p.unit.Ctx, "created_at DESC, id DESC", "scheduled_task_id=$1", task.ID)
		if err != nil {
			return nil, err
		}
		var status any
		if latest != nil {
			status = latest.Status
		}
		command := scheduledTaskHiddenCommand
		if update {
			command = task.Command
		}
		rows = append(rows, inertia.P("uuid", task.UUID, "name", task.Name, "enabled", task.Enabled, "disabledReason", task.DisabledReason,
			"command", command, "frequency", task.Frequency, "container", task.Container, "timeout", task.Timeout,
			"useShell", task.UseShell, "status", status))
	}
	zone, err := scheduledTaskZone(p.unit)
	if err != nil {
		return nil, err
	}
	return inertia.P("type", kind, "canUpdate", update, "canDelete", deletes,
		"isRunning", p.workload.DesiredState == workload.Running, "containerNames", []string{},
		"serverTimezone", zone, "openTask", open, "logLinesPerPage", 100, "tasks", rows,
		"urls", inertia.P("add", p.link(scheduledTasksRoute+".add"), "task", p.link(scheduledTasksRoute+".update", "task_uuid", "__TASK__"))), nil
}

func (p *page) scheduledTasks() (inertia.Props, error) {
	return scheduledTaskListProps(p, p.query.Get("task_uuid"))
}

func (p *stackPage) scheduledTasks() (inertia.Props, error) {
	taskUuid := p.query.Get("task_uuid")
	if taskUuid != "" {
		exists, err := models.Exists[models.ScheduledTask](p.unit.Ctx,
			"uuid=$1 AND node_workload_id IN (SELECT id FROM node_workloads WHERE node_stack_id=$2)", taskUuid, p.stack.ID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, webauth.NotFound
		}
	}
	workloads, err := models.List[models.NodeWorkload](p.unit.Ctx, "id", "node_stack_id=$1", p.stack.ID)
	if err != nil {
		return nil, err
	}
	services := []inertia.Props{}
	for _, w := range workloads {
		open := ""
		if taskUuid != "" {
			exists, err := models.Exists[models.ScheduledTask](p.unit.Ctx, "node_workload_id=$1 AND uuid=$2", w.ID, taskUuid)
			if err != nil {
				return nil, err
			}
			if exists {
				open = taskUuid
			}
		}
		tasks, err := scheduledTaskListProps(p.service(w), open)
		if err != nil {
			return nil, err
		}
		title := apiwrite.Headline(phpvalue.OrEmpty(w.StackService))
		services = append(services, inertia.P("uuid", w.UUID, "title", title, "tasks", tasks))
	}
	return inertia.P("services", services), nil
}

// AddScheduledTask is ScheduledTasksSection::add().
var AddScheduledTask = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	if enabled, err := clusternode.Enabled(p.unit.Ctx); err != nil {
		return nil, err
	} else if !enabled {
		return resources.Error(p.Context, "Nodes are turned off. Turn them on in Settings > Advanced to add a scheduled task.")
	}
	in := p.Form()
	if errs := in.Validate(apiwrite.Messages{"attributes.useShell": "run in a shell"},
		apiwrite.F("name", "required|string"), apiwrite.F("command", "required|string"), apiwrite.F("frequency", "required|string"),
		apiwrite.F("container", "nullable|string"), apiwrite.F("timeout", "required|integer|min:60|max:36000"), apiwrite.F("useShell", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !apiwrite.ValidateCron(in.Text("frequency")) {
		return resources.Error(p.Context, "Invalid Cron / Human expression.")
	}
	task, err := models.Create[models.ScheduledTask](p.unit.Ctx, apiwrite.M(
		"name", in.Text("name"), "command", in.Text("command"), "frequency", in.Text("frequency"),
		"container", in.Text("container"), "timeout", apiwrite.Int(in.Get("timeout")),
		"use_shell", in.Boolean("useShell", true), "team_id", p.workload.TeamID, "node_workload_id", p.workload.ID,
	))
	if err != nil {
		return nil, err
	}
	if err := scheduledTaskAudit(p, "created", task); err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P("saved", true),
		resources.Toast{Type: "success", Title: "Success", Text: "Scheduled task added."})
})

// UpdateScheduledTask is ScheduledTasksSection::update().
var UpdateScheduledTask = opened(func(p *page) (*webauth.Response, error) {
	task, err := scheduledTaskOf(p)
	if err != nil {
		return nil, err
	}
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("isEnabled", "boolean"), apiwrite.F("name", "string|required"), apiwrite.F("command", "string|required"),
		apiwrite.F("frequency", "string|required"), apiwrite.F("container", "string|nullable"),
		apiwrite.F("timeout", "integer|required|min:60|max:36000"), apiwrite.F("useShell", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !apiwrite.ValidateCron(in.Text("frequency")) {
		return resources.Error(p.Context, "Invalid Cron / Human expression.")
	}
	values := apiwrite.M(
		"enabled", in.Boolean("isEnabled", false),
		"name", phpvalue.Trim(in.Text("name")),
		"command", phpvalue.Trim(in.Text("command")),
		"frequency", phpvalue.Trim(in.Text("frequency")),
		"container", phpvalue.Trim(in.Text("container")),
		"timeout", apiwrite.Int(in.Get("timeout")),
		"use_shell", in.Boolean("useShell", false),
	)
	if err := scheduledTaskSave(p, task, values); err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P("saved", true),
		resources.Toast{Type: "success", Title: "Success", Text: "Scheduled task updated."})
})

// ToggleScheduledTask is ScheduledTasksSection::toggle().
var ToggleScheduledTask = opened(func(p *page) (*webauth.Response, error) {
	task, err := scheduledTaskOf(p)
	if err != nil {
		return nil, err
	}
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	enabled := !task.Enabled
	if err := scheduledTaskSave(p, task, apiwrite.M("enabled", enabled)); err != nil {
		return nil, err
	}
	if enabled {
		return resources.Success(p.Context, "Scheduled task enabled.")
	}
	return resources.Success(p.Context, "Scheduled task disabled.")
})

// ExecuteScheduledTask is ScheduledTasksSection::execute().
var ExecuteScheduledTask = opened(func(p *page) (*webauth.Response, error) {
	task, err := scheduledTaskOf(p)
	if err != nil {
		return nil, err
	}
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	p.unit.Dispatch(handoff.Job{Class: `App\Jobs\ScheduledTaskJob`, Args: handoff.Args{"task": handoff.Model("ScheduledTask", task.ID)}})
	if err := p.unit.Audit("ui.scheduled_task.executed", apiwrite.M(
		"team_id", p.workload.TeamID, "resource_uuid", p.workload.UUID, "resource_name", p.workload.Name,
		"scheduled_task_uuid", task.UUID, "scheduled_task_name", task.Name)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Scheduled task executed.")
})

// DeleteScheduledTask is ScheduledTasksSection::delete().
var DeleteScheduledTask = opened(func(p *page) (*webauth.Response, error) {
	task, err := scheduledTaskOf(p)
	if err != nil {
		return nil, err
	}
	for _, level := range []string{clusternode.Delete, clusternode.Write} {
		if err := p.need(level); err != nil {
			return nil, err
		}
	}
	if err := models.Delete(p.unit.Ctx, task); err != nil {
		return nil, err
	}
	if err := scheduledTaskAudit(p, "deleted", task); err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("success", "Scheduled task deleted.")))
})

// ScheduledTaskExecutions is ScheduledTasksSection::executions().
var ScheduledTaskExecutions = opened(func(p *page) (*webauth.Response, error) {
	task, err := scheduledTaskOf(p)
	if err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("selected", "nullable|integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	list, err := models.List[models.ScheduledTaskExecution](p.unit.Ctx, "created_at DESC, id DESC LIMIT 20", "scheduled_task_id=$1", task.ID)
	if err != nil {
		return nil, err
	}
	now, executions := p.unit.Now(), []inertia.Props{}
	for _, execution := range list {
		created := now
		if execution.CreatedAt != nil {
			created = *execution.CreatedAt
		}
		var duration any
		finished := now
		if execution.FinishedAt != nil {
			finished = *execution.FinishedAt
			duration = phptime.Duration(created, finished)
		}
		message := phpvalue.OrEmpty(execution.Message)
		executions = append(executions, inertia.P("id", execution.ID, "status", execution.Status,
			"createdAt", phptime.InServerZone(created, "UTC"), "duration", duration,
			"finishedAgo", phptime.Ago(finished, now), "hasOutput", len(message) > 0))
	}
	var selected any
	if in.Filled("selected") {
		found, err := models.First[models.ScheduledTaskExecution](p.unit.Ctx, "", "scheduled_task_id=$1 AND id=$2", task.ID, apiwrite.Int(in.Get("selected")))
		if err != nil {
			return nil, err
		}
		if found != nil {
			message, lines := phpvalue.OrEmpty(found.Message), []string{scheduledTaskHiddenCommand}
			switch {
			case !update:
			case message == "" || message == "0":
				lines = []string{"Waiting for task output..."}
			default:
				lines = strings.Split(message, "\n")
			}
			selected = inertia.P("id", found.ID, "status", found.Status, "lines", lines, "hasOutput", update && len(message) > 0)
		}
	}
	return p.JSON(http.StatusOK, inertia.P("canReadOutput", update, "executions", executions, "selected", selected))
})

// DownloadScheduledTaskLog is ScheduledTasksSection::download().
var DownloadScheduledTaskLog = opened(func(p *page) (*webauth.Response, error) {
	task, err := scheduledTaskOf(p)
	if err != nil {
		return nil, err
	}
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	list, err := models.List[models.ScheduledTaskExecution](p.unit.Ctx, "created_at DESC, id DESC LIMIT 20", "scheduled_task_id=$1", task.ID)
	if err != nil {
		return nil, err
	}
	id, _ := strconv.ParseInt(p.Params["execution_id"], 10, 64)
	message := ""
	found := false
	for _, execution := range list {
		if execution.ID == id {
			message, found = phpvalue.OrEmpty(execution.Message), true
			break
		}
	}
	if !found {
		return nil, webauth.NotFound
	}
	return &webauth.Response{Status: http.StatusOK, Body: []byte(message), Header: http.Header{
		"Content-Type": {"text/html; charset=utf-8"}, "Cache-Control": {"no-cache, private"},
		"Content-Disposition": {"attachment; filename=task-execution-" + strconv.FormatInt(id, 10) + ".log"},
	}}, nil
})
