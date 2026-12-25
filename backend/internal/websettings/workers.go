package websettings

import (
	"errors"
	"log"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/horizon"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/nophp"
	"app/internal/webauth"
	"app/internal/webform"
)

// workersPage shows the Go worker nodes. The page reads the workers prop again every few seconds.
func workersPage(c *webauth.Context) (*webauth.Response, error) {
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
	props := inertia.P("title", "Workers | Coolify", "workers", workers, "failedJobs", failed)
	if nophp.On() {
		props = props.With("withoutHorizon", true)
	}
	return c.Render("Settings/Workers", props)
}

func retryFailedJob(c *webauth.Context) (*webauth.Response, error) {
	return failedJob(c, "retried", "The job is in the queue again.", func(u *apiwrite.Unit, id string) (string, error) {
		return horizon.Retry(u.Ctx, u.Tx, u.DB, u.Queue, id)
	})
}

func deleteFailedJob(c *webauth.Context) (*webauth.Response, error) {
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
	return c.JSON(http.StatusOK, inertia.P("toast", webform.Notice("success", done)))
}
