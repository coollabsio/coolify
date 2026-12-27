// Package workers has the state of the queue workers and the actions for the failed jobs of the instance.
package workers

import (
	"context"
	"errors"

	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/horizon"
	"app/internal/live"
)

// Status returns the state of the workers. Only the effects need the queue, so a server that only reads has none.
func Status(c *api.Context) (any, error) {
	if c.Queue == nil {
		return nil, errors.New("no queue")
	}
	return live.Status(c.R.Context(), c.Queue)
}

// Pause is WorkersController::pause().
func Pause(c *apiwrite.Call) (*apiwrite.Response, error) {
	return setPaused(c, true, "paused", "The worker finishes its running jobs and takes no new one.")
}

// Continue is WorkersController::continue().
func Continue(c *apiwrite.Call) (*apiwrite.Response, error) {
	return setPaused(c, false, "continued", "The worker takes new jobs again.")
}

func setPaused(c *apiwrite.Call, paused bool, event, done string) (*apiwrite.Response, error) {
	if err := authorize(c); err != nil {
		return nil, err
	}
	queue, ok := c.Queue.(*handoff.Queue)
	if !ok {
		return nil, errors.New("no queue")
	}
	host := c.R.PathValue("host")
	if err := live.SetPaused(c.Ctx, queue, host, paused); errors.Is(err, live.ErrNoNode) {
		return nil, apiwrite.NotFound("Worker")
	} else if err != nil {
		return nil, err
	}
	if err := c.Audit("api.worker."+event, apiwrite.M("team_id", nil, "resource", "instance", "host", host)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, done)
}

func authorize(c *apiwrite.Call) error {
	if c.P.TeamID != 0 {
		return apiwrite.FailMessage(403, "Workers require a root-team API token.")
	}
	return c.AuthorizeAdmin("")
}

// FailedJobs lists the latest failed jobs.
func FailedJobs(c *api.Context) (any, error) {
	jobs, err := horizon.FailedJobs(c.R.Context(), c.DB, horizon.FailedLimit)
	return map[string]any{"failed_jobs": jobs}, err
}

// FailedJob is WorkersController::failedJob().
func FailedJob(c *api.Context) (any, error) {
	job, err := horizon.FindFailed(c.R.Context(), c.DB, c.R.PathValue("uuid"))
	if errors.Is(err, horizon.ErrNotFailed) {
		return nil, api.NotFound("Failed job")
	}
	if !c.P.HasAbility("read:sensitive") {
		job.Exception = nil
	}
	return job, err
}

// RetryFailedJob is WorkersController::retryFailedJob().
func RetryFailedJob(c *apiwrite.Call) (*apiwrite.Response, error) {
	return failedJob(c, "retried", "The job is in the queue again.", func(ctx context.Context, id string) (string, error) {
		return horizon.Retry(ctx, c.Tx, c.DB, c.Queue, id)
	})
}

// DeleteFailedJob is WorkersController::deleteFailedJob().
func DeleteFailedJob(c *apiwrite.Call) (*apiwrite.Response, error) {
	return failedJob(c, "deleted", "Failed job deleted.", func(ctx context.Context, id string) (string, error) {
		return horizon.Forget(ctx, c.Tx, id)
	})
}

func failedJob(c *apiwrite.Call, event, done string, change func(ctx context.Context, id string) (string, error)) (*apiwrite.Response, error) {
	if err := authorize(c); err != nil {
		return nil, err
	}
	id := c.R.PathValue("uuid")
	class, err := change(c.Ctx, id)
	var reason horizon.CannotRetry
	switch {
	case errors.Is(err, horizon.ErrNotFailed):
		return nil, apiwrite.NotFound("Failed job")
	case errors.As(err, &reason):
		return nil, apiwrite.FailMessage(422, "This job cannot run again: "+reason.Error()+".")
	case err != nil:
		return nil, err
	}
	if err := c.Audit("api.failed_job."+event, apiwrite.M("team_id", nil, "resource", "instance", "failed_job_uuid", id, "job", class)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, done)
}
