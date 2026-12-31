package clusterapplications

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/models"
)

const scheduledTaskResourceType = "cluster-application"

var scheduledTaskAllowedFields = []string{"name", "command", "frequency", "container", "timeout", "use_shell", "enabled"}
var scheduledTaskHiddenFields = []string{"id", "team_id", "application_id", "service_id", "node_workload_id"}
var scheduledTaskExecutionHiddenFields = []string{"id", "scheduled_task_id", "worker_host"}

func scheduledTaskInput(c *apiwrite.Call) (apiwrite.Input, error) {
	in, err := c.Body()
	if err != nil || !isStack(c) {
		return in, err
	}
	fields := []string{}
	for _, key := range in.Keys() {
		if key != "service" {
			fields = append(fields, key)
		}
	}
	return in.Only(fields...), nil
}

func scheduledTaskValidate(in apiwrite.Input, create bool) error {
	required := ""
	if create {
		required = "required|"
	}
	rules := []apiwrite.FieldRules{
		apiwrite.F("name", required+"string|max:255"),
		apiwrite.F("command", required+"string"),
		apiwrite.F("frequency", required+"string"),
		apiwrite.F("container", "string|nullable"),
		apiwrite.F("timeout", "integer|min:1|max:36000"),
		apiwrite.F("use_shell", "boolean"),
		apiwrite.F("enabled", "boolean"),
	}
	if err := validate(in, scheduledTaskAllowedFields, rules...); err != nil {
		return err
	}
	if (create || in.Has("frequency")) && !apiwrite.ValidateCron(in.Text("frequency")) {
		return apiwrite.InvalidField("frequency", "Invalid cron expression or frequency format.")
	}
	return nil
}

func scheduledTaskDeployFor(c *apiwrite.Call, enabled bool) error {
	if !enabled || c.P.HasAbility("deploy") {
		return nil
	}
	return apiwrite.FailMessage(403, "Missing required permissions: deploy. An enabled scheduled task runs commands in the resource containers, so it needs a token with the deploy permission.")
}

func scheduledTaskLoad(c *apiwrite.Call, workloadID int64, lock bool) (*apiwrite.Record, error) {
	var task *apiwrite.Record
	var err error
	if lock {
		task, err = c.Load("scheduled_task", "node_workload_id=$1 AND uuid=$2", workloadID, c.Param("task_uuid"))
	} else {
		found, err := models.First[models.ScheduledTask](c.Ctx, "", "node_workload_id=$1 AND uuid=$2", workloadID, c.Param("task_uuid"))
		if err != nil {
			return nil, err
		}
		if found == nil {
			return nil, apiwrite.FailMessage(404, "Scheduled task not found.")
		}
		return models.Record(c.Ctx, found)
	}
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, apiwrite.FailMessage(404, "Scheduled task not found.")
	}
	return task, nil
}

func scheduledTaskShow(c *apiwrite.Call, workloadID int64, task *apiwrite.Record) (*apiwrite.Map, error) {
	sensitive, err := canReadSecrets(c, workloadID)
	if err != nil {
		return nil, err
	}
	return scheduledTaskRow(task, sensitive, "command", scheduledTaskHiddenFields...), nil
}

func scheduledTaskRow(record *apiwrite.Record, sensitive bool, secretField string, hidden ...string) *apiwrite.Map {
	names := record.Fields()
	slices.Sort(names)
	last := []string{"created_at", "updated_at"}
	names = slices.DeleteFunc(names, func(name string) bool {
		return slices.Contains(last, name) || name == "uuid" || name == "name"
	})
	out := apiwrite.M()
	add := func(name string) {
		if !record.Has(name) || slices.Contains(hidden, name) || name == secretField && !sensitive {
			return
		}
		out.Set(name, record.Get(name))
	}
	add("uuid")
	add("name")
	for _, name := range names {
		add(name)
	}
	for _, name := range last {
		add(name)
	}
	return out
}

func scheduledTaskAudit(c *apiwrite.Call, action string, resource *models.NodeWorkload, task *apiwrite.Record, more ...any) error {
	args := []any{
		"team_id", c.P.TeamID, "task_uuid", task.UUID(), "task_name", task.Get("name"),
		"resource_type", scheduledTaskResourceType, "resource_uuid", resource.UUID,
	}
	args = append(args, more...)
	return c.Audit("api.scheduled_task."+action, apiwrite.M(args...))
}

// ListScheduledTasks lists the scheduled tasks of a cluster application, database, or stack service.
func ListScheduledTasks(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	tasks, err := c.List("scheduled_task", "name,id", "node_workload_id=$1", found.ID)
	if err != nil {
		return nil, err
	}
	sensitive, err := canReadSecrets(c, found.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, task := range tasks {
		list = append(list, scheduledTaskRow(task, sensitive, "command", scheduledTaskHiddenFields...))
	}
	return apiwrite.JSON(200, list)
}

// CreateScheduledTask creates a scheduled task for a cluster application, database, or stack service.
func CreateScheduledTask(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := scheduledTaskInput(c)
	if err != nil {
		return nil, err
	}
	if err := scheduledTaskValidate(in, true); err != nil {
		return nil, err
	}
	enabled := in.Boolean("enabled", true)
	if err := scheduledTaskDeployFor(c, enabled); err != nil {
		return nil, err
	}
	timeout := any(300)
	if in.Has("timeout") {
		timeout = in.Get("timeout")
	}
	task, err := c.Create("scheduled_task", apiwrite.M(
		"name", in.Get("name"), "command", in.Get("command"), "frequency", in.Get("frequency"),
		"container", in.Get("container"), "timeout", timeout, "use_shell", in.Boolean("use_shell", true),
		"enabled", enabled, "team_id", c.P.TeamID, "node_workload_id", found.ID,
	))
	if err != nil {
		return nil, err
	}
	if err := scheduledTaskAudit(c, "created", found, task); err != nil {
		return nil, err
	}
	row, err := scheduledTaskShow(c, found.ID, task)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, row)
}

// UpdateScheduledTask changes a scheduled task of a cluster application, database, or stack service.
func UpdateScheduledTask(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := scheduledTaskInput(c)
	if err != nil {
		return nil, err
	}
	if in.Len() == 0 {
		return nil, apiwrite.FailMessage(422, "At least one field must be provided.")
	}
	if err := scheduledTaskValidate(in, false); err != nil {
		return nil, err
	}
	task, err := scheduledTaskLoad(c, found.ID, true)
	if err != nil {
		return nil, err
	}
	enabled := in.Boolean("enabled", apiwrite.Bool(task.Raw("enabled")))
	if err := scheduledTaskDeployFor(c, enabled); err != nil {
		return nil, err
	}
	for _, field := range scheduledTaskAllowedFields {
		if !in.Has(field) {
			continue
		}
		if err := task.Set(field, in.Get(field)); err != nil {
			return nil, err
		}
	}
	changed := task.ChangedFields()
	if err := c.Save(task); err != nil {
		return nil, err
	}
	if len(changed) > 0 {
		if err := scheduledTaskAudit(c, "updated", found, task, "changed_fields", changed); err != nil {
			return nil, err
		}
	}
	row, err := scheduledTaskShow(c, found.ID, task)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, row)
}

// DeleteScheduledTask deletes a scheduled task of a cluster application, database, or stack service.
func DeleteScheduledTask(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Delete)
	if err != nil {
		return nil, err
	}
	task, err := scheduledTaskLoad(c, found.ID, true)
	if err != nil {
		return nil, err
	}
	if err := c.Delete(task); err != nil {
		return nil, err
	}
	if err := scheduledTaskAudit(c, "deleted", found, task); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Scheduled task deleted.")
}

// ScheduledTaskExecutions lists the executions of a scheduled task of a cluster application, database, or stack service.
func ScheduledTaskExecutions(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	task, err := scheduledTaskLoad(c, found.ID, false)
	if err != nil {
		return nil, err
	}
	limit, offset, invalid := apipage.Pagination(c.R.URL.RawQuery)
	if invalid != nil {
		return nil, apiwrite.Fail(422, invalid)
	}
	order := "created_at DESC, id DESC"
	header := http.Header{}
	if limit > 0 {
		total, err := models.Count[models.ScheduledTaskExecution](c.Ctx, "scheduled_task_id=$1", task.ID())
		if err != nil {
			return nil, err
		}
		header.Set("X-Total-Count", strconv.Itoa(total))
		order += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, offset)
	}
	rows, err := c.List("scheduled_task_execution", order, "scheduled_task_id=$1", task.ID())
	if err != nil {
		return nil, err
	}
	sensitive, err := canReadSecrets(c, found.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, execution := range rows {
		list = append(list, scheduledTaskRow(execution, sensitive, "message", scheduledTaskExecutionHiddenFields...))
	}
	return &apiwrite.Response{Status: 200, Body: list, Header: header}, nil
}

// ExecuteScheduledTask queues a scheduled task of a cluster application, database, or stack service now.
func ExecuteScheduledTask(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	task, err := scheduledTaskLoad(c, found.ID, false)
	if err != nil {
		return nil, err
	}
	c.Dispatch(handoff.Job{Class: `App\Jobs\ScheduledTaskJob`, Args: handoff.Args{"task": handoff.Model("ScheduledTask", task.ID())}})
	if err := scheduledTaskAudit(c, "executed", found, task); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Scheduled task execution queued.")
}
