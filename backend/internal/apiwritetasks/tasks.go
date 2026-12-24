// Package apiwritetasks ports the write actions of ScheduledTasksController.
package apiwritetasks

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/handoff"
)

var (
	fields     = []string{"name", "command", "frequency", "container", "timeout", "use_shell", "enabled"}
	hidden     = []string{"id", "team_id", "application_id", "service_id"}
	errMissing = apiwrite.FailMessage(404, "Scheduled task not found.")
)

// target is the application or service of the route.
type target struct {
	*apiwrite.Resource
	call *apiwrite.Call
	kind string
	task string
}

// find loads the resource. PHP reads $request->uuid and $request->task_uuid, where a field of the request replaces the
// one of the route.
func find(c *apiwrite.Call, kind, ability string) (*target, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	param := func(name string) string {
		if in.Has(name) {
			return in.Text(name)
		}
		return c.Param(name)
	}
	resource, err := c.Find(kind, param("uuid"))
	if err != nil {
		return nil, err
	}
	return &target{resource, c, kind, param("task_uuid")}, c.Authorize(ability, resource)
}

func (t *target) load() (*apiwrite.Record, error) {
	task, err := t.call.Load("scheduled_task", t.kind+"_id=$1 AND uuid=$2", t.ID(), t.task)
	if err == nil && task == nil {
		err = errMissing
	}
	return task, err
}

func (t *target) audit(action string, task *apiwrite.Record, more ...any) error {
	return t.call.Audit("api.scheduled_task."+action, apiwrite.M(append([]any{
		"team_id", t.call.P.TeamID, "task_uuid", task.UUID(), "task_name", task.Get("name"), "resource_type", t.kind, "resource_uuid", t.UUID(),
	}, more...)...))
}

func (t *target) show(task *apiwrite.Record) *apiwrite.Map {
	names := task.Fields()
	slices.Sort(names)
	last := []string{"created_at", "updated_at"}
	names = slices.DeleteFunc(names, func(name string) bool { return slices.Contains(last, name) })
	out := apiwrite.M()
	for _, name := range slices.Concat([]string{"uuid", "name"}, names, last) {
		if !task.Has(name) || slices.Contains(hidden, name) || name == "command" && !t.call.P.CanReadResourceSecrets(t.Project, t.Environment, t.UUID()) {
			continue
		}
		out.Set(name, task.Get(name))
	}
	return out
}

func validate(in apiwrite.Input, required ...any) error {
	rules := func(more ...any) []any { return append(slices.Clone(required), more...) }
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("name", rules("string|max:255")...),
		apiwrite.F("command", rules("string")...),
		apiwrite.F("frequency", rules("string")...),
		apiwrite.F("container", "string|nullable"),
		apiwrite.F("timeout", "integer|min:1|max:36000"),
		apiwrite.F("use_shell", "boolean"),
		apiwrite.F("enabled", "boolean")).Extra(in, fields...)
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	if (len(required) > 0 || in.Has("frequency")) && !apiwrite.ValidateCron(in.Text("frequency")) {
		return apiwrite.InvalidField("frequency", "Invalid cron expression or frequency format.")
	}
	return nil
}

// deployFor needs the deploy permission for an enabled task, because the scheduler runs its command in the containers.
func (t *target) deployFor(enabled bool) error {
	if !enabled || t.call.P.HasAbility("deploy") {
		return nil
	}
	return apiwrite.FailMessage(403, "Missing required permissions: deploy. An enabled scheduled task runs commands in the resource containers, so it needs a token with the deploy permission.")
}

// Create is createTask().
func Create(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind, "update")
		if err != nil {
			return nil, err
		}
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		if err := validate(in, "required"); err != nil {
			return nil, err
		}
		enabled := in.Boolean("enabled", true)
		if err := t.deployFor(enabled); err != nil {
			return nil, err
		}
		timeout := any(300)
		if in.Has("timeout") {
			timeout = in.Get("timeout")
		}
		task, err := c.Create("scheduled_task", apiwrite.M(
			"name", in.Get("name"), "command", in.Get("command"), "frequency", in.Get("frequency"), "container", in.Get("container"),
			"timeout", timeout, "use_shell", in.Boolean("use_shell", true), "enabled", enabled, "team_id", c.P.TeamID, kind+"_id", t.ID(),
		))
		if err != nil {
			return nil, err
		}
		if err := t.audit("created", task); err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, t.show(task))
	}
}

// Update is updateTask().
func Update(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind, "update")
		if err != nil {
			return nil, err
		}
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		if in.Len() == 0 {
			return nil, apiwrite.FailMessage(422, "At least one field must be provided.")
		}
		if err := validate(in); err != nil {
			return nil, err
		}
		task, err := t.load()
		if err != nil {
			return nil, err
		}
		if err := t.deployFor(in.Boolean("enabled", apiwrite.Bool(task.Raw("enabled")))); err != nil {
			return nil, err
		}
		for _, field := range fields {
			if in.Has(field) {
				if err := task.Set(field, in.Get(field)); err != nil {
					return nil, err
				}
			}
		}
		changed := task.ChangedFields()
		if err := c.Save(task); err != nil {
			return nil, err
		}
		if len(changed) > 0 {
			if err := t.audit("updated", task, "changed_fields", changed); err != nil {
				return nil, err
			}
		}
		return apiwrite.JSON(200, t.show(task))
	}
}

// Delete is deleteTask().
func Delete(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind, "delete")
		if err != nil {
			return nil, err
		}
		task, err := t.load()
		if err != nil {
			return nil, err
		}
		if err := c.Delete(task); err != nil {
			return nil, err
		}
		if err := t.audit("deleted", task); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Scheduled task deleted.")
	}
}

// Execute is executeTask().
func Execute(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind, "update")
		if err != nil {
			return nil, err
		}
		task, err := t.load()
		if err != nil {
			return nil, err
		}
		c.Dispatch(handoff.Job{Class: `App\Jobs\ScheduledTaskJob`, Args: handoff.Args{"task": handoff.Model("ScheduledTask", task.ID())}})
		if err := t.audit("executed", task); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Scheduled task execution queued.")
	}
}
