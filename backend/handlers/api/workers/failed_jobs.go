// Package workers has the actions for the failed jobs of the instance.
package workers

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/horizon"
)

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
	if c.P.TeamID != 0 {
		return nil, apiwrite.FailMessage(403, "Workers require a root-team API token.")
	}
	if err := c.AuthorizeAdmin(""); err != nil {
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
