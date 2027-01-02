package ops

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"app/internal/activity"
	"app/internal/live"
)

func TestReasonOfAFailedTask(t *testing.T) {
	// The worker joins the cause of the timeout with the error of the job.
	timedOut := errors.Join(fmt.Errorf("Job %w", live.ErrTimeout), context.DeadlineExceeded)
	for _, test := range []struct {
		task  activity.Task
		cause error
		want  string
	}{
		{activity.Task{Timeout: 3900}, timedOut, "The command on the server timed out after 3900 seconds."},
		{activity.Task{}, timedOut, "The command on the server timed out after 600 seconds."},
		{activity.Task{Timeout: 3900}, errors.New("no such image"), "no such image"},
	} {
		if got := reason(test.task, test.cause).Error(); got != test.want {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}
