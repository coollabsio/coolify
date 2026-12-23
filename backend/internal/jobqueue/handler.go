// Package jobqueue exercises Go jobs against disposable PostgreSQL fixtures.
// No PHP queue, remote server or third-party transport is used.
package jobqueue

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// Handler must limit its effects to the supplied transaction. Returning
// an error rolls back all handler writes before the next attempt is scheduled.
type Handler func(context.Context, pgx.Tx, json.RawMessage) error

type Installer func(context.Context, pgx.Tx) error

type jobKey struct{}
type currentJob struct {
	Result
	now time.Time
}

// JobID identifies a logical job across attempts. It is zero outside a worker.
func JobID(ctx context.Context) int64 {
	job, _ := ctx.Value(jobKey{}).(currentJob)
	return job.ID
}

// Attempt is the current one-based attempt number, or zero outside a worker.
func Attempt(ctx context.Context) int {
	job, _ := ctx.Value(jobKey{}).(currentJob)
	return job.Attempts
}

// Now returns the synthetic worker clock, or the zero time outside a worker.
func Now(ctx context.Context) time.Time {
	job, _ := ctx.Value(jobKey{}).(currentJob)
	return job.now
}
