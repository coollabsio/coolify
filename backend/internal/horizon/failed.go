package horizon

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/sqltext"
)

// FailedLimit is App\Services\FailedJobs::LIMIT.
const FailedLimit = 100

// FailedJob is a job that failed in PHP or in Go. Its arguments can hold secrets, so they are not in it.
type FailedJob struct {
	UUID     string `json:"uuid"`
	Class    string `json:"class"`
	Error    string `json:"error"` // The first line of the exception.
	FailedAt int64  `json:"failed_at"`
}

// FailedJobs returns the newest failed jobs. A limit of 0 returns all.
func FailedJobs(ctx context.Context, db *sqltext.DB, limit int) ([]FailedJob, error) {
	rows, err := db.QueryContext(ctx, `SELECT uuid,failed_at,payload,exception FROM failed_jobs ORDER BY id DESC LIMIT NULLIF($1,0)`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []FailedJob{}
	for rows.Next() {
		var job FailedJob
		var at time.Time
		var payload, cause string
		if err := rows.Scan(&job.UUID, &at, &payload, &cause); err != nil {
			return nil, err
		}
		job.summarize(at, payload, cause)
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

// FailedJobDetails is a failed job with its full exception. The tags name the records of the job.
type FailedJobDetails struct {
	FailedJob
	Queue     *string  `json:"queue"` // Null for a job of Go from before it recorded the queue.
	Tags      []string `json:"tags"`
	Exception *string  `json:"exception,omitempty"` // It can hold secrets, so the API gives it only with read:sensitive.
}

// FindFailed returns one failed job, or ErrNotFailed.
func FindFailed(ctx context.Context, db *sqltext.DB, uuid string) (FailedJobDetails, error) {
	job := FailedJobDetails{Tags: []string{}}
	var at time.Time
	var payload, queue, cause string
	err := db.QueryRowContext(ctx, `SELECT uuid,failed_at,payload,exception,queue FROM failed_jobs WHERE uuid=$1`, uuid).
		Scan(&job.UUID, &at, &payload, &cause, &queue)
	if errors.Is(err, sql.ErrNoRows) {
		return job, ErrNotFailed
	}
	if err != nil {
		return job, err
	}
	job.summarize(at, payload, cause)
	job.Exception = &cause
	var data struct{ Data struct{ Class, Queue string } }
	var tags struct{ Tags []string }
	_, _ = json.Unmarshal([]byte(payload), &data), json.Unmarshal([]byte(payload), &tags)
	// Go writes each of its jobs with the queue "high", and the real one in the data. Older rows have none there.
	if data.Data.Queue != "" {
		job.Queue = &data.Data.Queue
	} else if data.Data.Class == "" {
		job.Queue = &queue
	}
	job.Tags = append(job.Tags, tags.Tags...)
	return job, nil
}

func (job *FailedJob) summarize(at time.Time, payload, cause string) {
	cause, _, _ = strings.Cut(remote.Redact(cause, nil, nil), "\n")
	if letters := []rune(cause); len(letters) > 500 {
		cause = string(letters[:500])
	}
	job.Class, job.Error = failedClass(payload), cause
	job.FailedAt = time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), 0, time.UTC).Unix()
}

// failedClass finds the class of a job that Go gave to PHP in the data.
func failedClass(payload string) string {
	var name struct{ DisplayName string }
	var job struct{ Data struct{ Class string } }
	_, _ = json.Unmarshal([]byte(payload), &name), json.Unmarshal([]byte(payload), &job)
	return cmp.Or(job.Data.Class, name.DisplayName, "Unknown")
}

// ErrNotFailed means that there is no failed job with the uuid.
var ErrNotFailed = errors.New("no failed job matches the given ID")

// CannotRetry is the reason why Go cannot run a job. The job stays in the list.
type CannotRetry struct{ error }

// Forget deletes a failed job and returns its class.
func Forget(ctx context.Context, tx apiwrite.Querier, uuid string) (string, error) {
	payload, err := take(ctx, tx, uuid)
	return failedClass(payload), err
}

// Retry queues a failed job again, also one that failed in PHP, and returns its class. Of two retries at the same time,
// one finds no job.
func Retry(ctx context.Context, tx apiwrite.Querier, db *sqltext.DB, jobs apiwrite.Dispatcher, uuid string) (string, error) {
	q, ok := jobs.(*handoff.Queue)
	if !ok {
		return "", errors.New("a retry needs the job queue")
	}
	payload, err := take(ctx, tx, uuid)
	if err != nil {
		return "", err
	}
	job, err := Read(ctx, db, q, []byte(payload))
	if err != nil {
		return "", CannotRetry{err}
	}
	return failedClass(payload), q.PushSealed(ctx, job)
}

func take(ctx context.Context, tx apiwrite.Querier, uuid string) (payload string, err error) {
	err = tx.QueryRowContext(ctx, `DELETE FROM failed_jobs WHERE uuid=$1 RETURNING payload`, uuid).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFailed
	}
	return payload, err
}
