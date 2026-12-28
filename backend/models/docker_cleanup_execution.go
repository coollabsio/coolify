package models

import "time"

// DockerCleanupExecution is a row of docker_cleanup_executions.
type DockerCleanupExecution struct {
	ID         int64      `db:"id" json:"id"`
	UUID       string     `db:"uuid" json:"uuid"`
	Status     string     `db:"status" json:"status"`
	Message    *string    `db:"message" json:"message"`
	CleanupLog *JSON      `db:"cleanup_log" json:"cleanup_log"`
	ServerID   int64      `db:"server_id" json:"server_id"`
	CreatedAt  *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt  *time.Time `db:"updated_at" json:"updated_at"`
	FinishedAt *time.Time `db:"finished_at" json:"finished_at"`
}

func (DockerCleanupExecution) TableName() string  { return "docker_cleanup_executions" }
func (DockerCleanupExecution) RecordKind() string { return "docker_cleanup_execution" }
