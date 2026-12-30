package models

import "time"

// ScheduledTask is a row of scheduled_tasks.
type ScheduledTask struct {
	ID                  int64      `db:"id" json:"id"`
	UUID                string     `db:"uuid" json:"uuid"`
	Enabled             bool       `db:"enabled" json:"enabled"`
	Name                string     `db:"name" json:"name"`
	Command             string     `db:"command" json:"command"`
	Frequency           string     `db:"frequency" json:"frequency"`
	Container           *string    `db:"container" json:"container"`
	CreatedAt           *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt           *time.Time `db:"updated_at" json:"updated_at"`
	ApplicationID       *int64     `db:"application_id" json:"application_id"`
	ServiceID           *int64     `db:"service_id" json:"service_id"`
	TeamID              int64      `db:"team_id" json:"team_id"`
	Timeout             int64      `db:"timeout" json:"timeout"`
	ConsecutiveFailures int64      `db:"consecutive_failures" json:"consecutive_failures"`
	FailingSince        *time.Time `db:"failing_since" json:"failing_since"`
	DisabledReason      *string    `db:"disabled_reason" json:"disabled_reason"`
	UseShell            bool       `db:"use_shell" json:"use_shell"`
	NodeWorkloadID      *int64     `db:"node_workload_id" json:"node_workload_id"`
}

func (ScheduledTask) TableName() string  { return "scheduled_tasks" }
func (ScheduledTask) RecordKind() string { return "scheduled_task" }
