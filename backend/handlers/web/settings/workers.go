package settings

import (
	"errors"
	"log"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/horizon"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/webauth"
	"app/internal/webshell"
)

// Workers shows the Go worker nodes. The page reads the workers prop again every second.
func Workers(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return dashboard(c)
	}
	queue, ok := c.Acting().Queue.(*handoff.Queue)
	if !ok {
		return nil, errors.New("the workers page needs the job queue")
	}
	workers, err := live.Status(c, queue)
	if err != nil {
		log.Printf("workers page: %v", err)
		return nil, &webauth.Abort{Status: http.StatusInternalServerError, Message: "Cannot read the Go queues."}
	}
	failed, err := horizon.FailedJobs(c, c.App.DB, horizon.FailedLimit)
	if err != nil {
		return nil, err
	}
	return c.Render("Settings/Workers", inertia.P("title", "Workers | Coolify", "workers", workers, "failedJobs", failed))
}

// FailedJob gives the details of one failed job, which the page shows after a click on it.
func FailedJob(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	job, err := horizon.FindFailed(c, c.App.DB, c.Params["uuid"])
	if errors.Is(err, horizon.ErrNotFailed) {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: "Failed job not found."}
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, job)
}

func PauseWorker(c *webauth.Context) (*webauth.Response, error) {
	return setPaused(c, true, "paused", "The worker finishes its running jobs and takes no new one.")
}

func ContinueWorker(c *webauth.Context) (*webauth.Response, error) {
	return setPaused(c, false, "continued", "The worker takes new jobs again.")
}

// setPaused changes one worker node. The node reports its new state in a few seconds.
func setPaused(c *webauth.Context, paused bool, event, done string) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	queue, ok := c.Acting().Queue.(*handoff.Queue)
	if !ok {
		return nil, errors.New("the workers page needs the job queue")
	}
	host := c.Params["host"]
	err := c.Write(func(u *apiwrite.Unit) error {
		if err := live.SetPaused(u.Ctx, queue, host, paused); err != nil {
			return err
		}
		return u.Audit("ui.worker."+event, apiwrite.M("team_id", nil, "resource", "instance", "host", host))
	})
	if errors.Is(err, live.ErrNoNode) {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: "Worker not found."}
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("success", done)))
}

// SetWorkerSlots changes how many jobs a pool of a worker runs at the same time.
func SetWorkerSlots(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	in := c.Form()
	if errs := in.Validate(nil, live.SlotsRules...); errs.Any() {
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", errs.Summary(), "errors", errs))
	}
	queue, ok := c.Acting().Queue.(*handoff.Queue)
	if !ok {
		return nil, errors.New("the workers page needs the job queue")
	}
	host, pool := c.Params["host"], in.Text("pool")
	err := c.Write(func(u *apiwrite.Unit) error {
		if err := live.SetSlots(u.Ctx, queue, c.Cloud(), host, pool, live.SlotsFrom(in)); err != nil {
			return err
		}
		return u.Audit("ui.worker.slots_changed", apiwrite.M("team_id", nil, "resource", "instance", "host", host, "pool", pool, "slots", in.Get("slots")))
	})
	if errors.Is(err, live.ErrNoPool) {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: "Worker pool not found."}
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("success", live.SlotsSaved)))
}

func RetryFailedJob(c *webauth.Context) (*webauth.Response, error) {
	return failedJob(c, "retried", "The job is in the queue again.", func(u *apiwrite.Unit, id string) (string, error) {
		return horizon.Retry(u.Ctx, u.Tx, u.DB, u.Queue, id)
	})
}

func DeleteFailedJob(c *webauth.Context) (*webauth.Response, error) {
	return failedJob(c, "deleted", "Failed job deleted.", func(u *apiwrite.Unit, id string) (string, error) {
		return horizon.Forget(u.Ctx, u.Tx, id)
	})
}

// failedJob changes one failed job. The page reads the list again.
func failedJob(c *webauth.Context, event, done string, change func(u *apiwrite.Unit, id string) (string, error)) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, webauth.Forbidden
	}
	id := c.Params["uuid"]
	err := c.Write(func(u *apiwrite.Unit) error {
		class, err := change(u, id)
		if err != nil {
			return err
		}
		return u.Audit("ui.failed_job."+event, apiwrite.M("team_id", nil, "resource", "instance", "failed_job_uuid", id, "job", class))
	})
	var reason horizon.CannotRetry
	switch {
	case errors.Is(err, horizon.ErrNotFailed):
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: "Failed job not found."}
	case errors.As(err, &reason):
		return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", "This job cannot run again: "+reason.Error()+"."))
	case err != nil:
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("success", done)))
}
