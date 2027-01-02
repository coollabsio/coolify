package models

import "time"

// ScheduledTaskExecution is a row of scheduled_task_executions.
type ScheduledTaskExecution struct {
	ID              int64      `db:"id" json:"id"`
	UUID            string     `db:"uuid" json:"uuid"`
	Status          string     `db:"status" json:"status"`
	Message         *string    `db:"message" json:"message"`
	ScheduledTaskID int64      `db:"scheduled_task_id" json:"scheduled_task_id"`
	CreatedAt       *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at" json:"updated_at"`
	FinishedAt      *time.Time `db:"finished_at" json:"finished_at"`
	StartedAt       *time.Time `db:"started_at" json:"started_at"`
	RetryCount      int64      `db:"retry_count" json:"retry_count"`
	Duration        *string    `db:"duration" json:"duration"`
	ErrorDetails    *string    `db:"error_details" json:"error_details"`
	WorkerHost      *string    `db:"worker_host" json:"-"`
}

func (ScheduledTaskExecution) TableName() string  { return "scheduled_task_executions" }
func (ScheduledTaskExecution) RecordKind() string { return "scheduled_task_execution" }
