package models

import "time"

// ScheduledJobDelivery is a row of scheduled_job_deliveries.
type ScheduledJobDelivery struct {
	ID           int64      `db:"id" json:"id"`
	UUID         string     `db:"uuid" json:"uuid"`
	ScheduleKey  string     `db:"schedule_key" json:"schedule_key"`
	ScheduledFor time.Time  `db:"scheduled_for" json:"scheduled_for"`
	JobType      string     `db:"job_type" json:"job_type"`
	ResourceID   int64      `db:"resource_id" json:"resource_id"`
	Payload      *JSON      `db:"payload" json:"payload"`
	Status       string     `db:"status" json:"status"`
	ClaimToken   *string    `db:"claim_token" json:"claim_token"`
	EnqueuedAt   *time.Time `db:"enqueued_at" json:"enqueued_at"`
	StartedAt    *time.Time `db:"started_at" json:"started_at"`
	CreatedAt    *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt    *time.Time `db:"updated_at" json:"updated_at"`
}

func (ScheduledJobDelivery) TableName() string  { return "scheduled_job_deliveries" }
func (ScheduledJobDelivery) RecordKind() string { return "scheduled_job_delivery" }
