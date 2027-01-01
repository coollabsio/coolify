package models

import "time"

// DatabaseColumns are the columns that the ten standalone databases share.
type DatabaseColumns struct {
	ID                             int64      `db:"id" json:"id"`
	UUID                           string     `db:"uuid" json:"uuid"`
	Name                           string     `db:"name" json:"name"`
	Description                    *string    `db:"description" json:"description"`
	IsLogDrainEnabled              bool       `db:"is_log_drain_enabled" json:"is_log_drain_enabled"`
	DeletedAt                      *time.Time `db:"deleted_at" json:"deleted_at"`
	Status                         string     `db:"status" json:"status"`
	Image                          string     `db:"image" json:"image"`
	IsPublic                       bool       `db:"is_public" json:"is_public"`
	LimitsMemory                   string     `db:"limits_memory" json:"limits_memory"`
	LimitsMemorySwap               string     `db:"limits_memory_swap" json:"limits_memory_swap"`
	LimitsMemorySwappiness         int64      `db:"limits_memory_swappiness" json:"limits_memory_swappiness"`
	LimitsMemoryReservation        string     `db:"limits_memory_reservation" json:"limits_memory_reservation"`
	LimitsCPUs                     string     `db:"limits_cpus" json:"limits_cpus"`
	LimitsCpuset                   *string    `db:"limits_cpuset" json:"limits_cpuset"`
	LimitsCPUShares                int64      `db:"limits_cpu_shares" json:"limits_cpu_shares"`
	StartedAt                      *time.Time `db:"started_at" json:"started_at"`
	DestinationType                string     `db:"destination_type" json:"destination_type"`
	DestinationID                  int64      `db:"destination_id" json:"destination_id"`
	EnvironmentID                  *int64     `db:"environment_id" json:"environment_id"`
	CreatedAt                      *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                      *time.Time `db:"updated_at" json:"updated_at"`
	ConfigHash                     *string    `db:"config_hash" json:"config_hash"`
	CustomDockerRunOptions         *string    `db:"custom_docker_run_options" json:"-"`
	LastOnlineAt                   time.Time  `db:"last_online_at" json:"last_online_at"`
	RestartCount                   int64      `db:"restart_count" json:"restart_count"`
	LastRestartAt                  *time.Time `db:"last_restart_at" json:"last_restart_at"`
	LastRestartType                *string    `db:"last_restart_type" json:"last_restart_type"`
	HealthCheckEnabled             bool       `db:"health_check_enabled" json:"health_check_enabled"`
	HealthCheckInterval            int64      `db:"health_check_interval" json:"health_check_interval"`
	HealthCheckTimeout             int64      `db:"health_check_timeout" json:"health_check_timeout"`
	HealthCheckRetries             int64      `db:"health_check_retries" json:"health_check_retries"`
	HealthCheckStartPeriod         int64      `db:"health_check_start_period" json:"health_check_start_period"`
	RedactAllEnvValuesInLogs       bool       `db:"redact_all_env_values_in_logs" json:"redact_all_env_values_in_logs"`
	IncludeCoolifyDefaultVariables bool       `db:"include_coolify_default_variables" json:"include_coolify_default_variables"`
}
