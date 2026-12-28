package models

import "time"

// ScheduledJobState is a row of scheduled_job_states.
type ScheduledJobState struct {
	ID               int64      `db:"id" json:"id"`
	UUID             string     `db:"uuid" json:"uuid"`
	ScheduleKey      string     `db:"schedule_key" json:"schedule_key"`
	LastScheduledFor *time.Time `db:"last_scheduled_for" json:"last_scheduled_for"`
	CreatedAt        *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt        *time.Time `db:"updated_at" json:"updated_at"`
}

func (ScheduledJobState) TableName() string  { return "scheduled_job_states" }
func (ScheduledJobState) RecordKind() string { return "scheduled_job_state" }
