package broadcast

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
)

// arguments has every constructor parameter of the events.
type arguments struct {
	TeamID         *int64            `json:"teamId"`
	UserID         json.RawMessage   `json:"userId"` // A number or a text.
	DeploymentUUID string            `json:"deploymentUuid"`
	ActivityID     *int64            `json:"activityId"`
	ServerUUID     *string           `json:"serverUuid"`
	ResourceUUID   string            `json:"resourceUuid"`
	ScanUUID       string            `json:"scanUuid"`
	Final          *bool             `json:"final"`
	Version        *string           `json:"version"`
	Server         *handoff.ModelRef `json:"server"`
	Execution      *handoff.ModelRef `json:"execution"`
}

type builder func(ctx context.Context, d *live.Deps, a arguments) (event, error)

// events has the events that a page can receive. ApplicationStopFailed and DnsRecordConfigurationFinished encrypt
// serialized PHP data for PHP, so PHP sends them.
var events = map[string]builder{
	"ApplicationConfigurationChanged": teamOnly,
	"ApplicationStatusChanged":        teamOnly,
	"BackupCreated":                   teamOnly,
	"CloudflareTunnelConfigured":      teamOnly,
	"DatabaseProxyStopped":            teamOnly,
	"FileStorageChanged":              teamOnly,
	"ScheduledTaskDone":               teamOnly,
	"ServiceChecked":                  teamOnly,
	"ServiceStatusChanged":            teamOnly,
	"TestEvent":                       teamOnly,
	"DatabaseStatusChanged": func(_ context.Context, _ *live.Deps, a arguments) (event, error) {
		var user any
		if len(a.UserID) > 0 {
			value, err := apiwrite.Decode(a.UserID)
			if err != nil {
				return event{}, live.Fail(err)
			}
			user = value
		}
		if user == nil {
			return event{}, nil
		}
		return event{"user." + apiwrite.String(user), apiwrite.M("userId", user)}, nil
	},
	"DeploymentLogUpdated": func(_ context.Context, _ *live.Deps, a arguments) (event, error) {
		return event{"deployment." + a.DeploymentUUID, []any{}}, nil
	},
	"DeploymentQueueChanged": func(_ context.Context, _ *live.Deps, a arguments) (event, error) {
		return event{a.team(), []any{}}, nil
	},
	"DockerCleanupDone": func(ctx context.Context, d *live.Deps, a arguments) (event, error) {
		if a.Execution == nil {
			return event{}, live.Fail(errArgument)
		}
		var server, team *int64
		var status string
		err := d.DB.QueryRowContext(ctx, "SELECT e.server_id, e.status, s.team_id FROM docker_cleanup_executions e LEFT JOIN servers s ON s.id = e.server_id AND s.deleted_at IS NULL WHERE e.id = $1", a.Execution.ID).Scan(&server, &status, &team)
		if err != nil {
			return event{}, missing(err)
		}
		return event{channel(team), apiwrite.M("executionId", a.Execution.ID, "serverId", nullable(server), "status", status)}, nil
	},
	"ImageScanUpdated": func(_ context.Context, _ *live.Deps, a arguments) (event, error) {
		return event{a.team(), apiwrite.M("resourceUuid", a.ResourceUUID, "scanUuid", a.ScanUUID, "final", a.Final == nil || *a.Final)}, nil
	},
	"ProxyStatusChangedUI": func(_ context.Context, _ *live.Deps, a arguments) (event, error) {
		return event{a.team(), apiwrite.M("activityId", nullable(a.ActivityID), "teamId", nullable(a.TeamID))}, nil
	},
	"SentinelRestarted": func(ctx context.Context, d *live.Deps, a arguments) (event, error) {
		team, uuid, err := server(ctx, d, a)
		return event{channel(team), apiwrite.M("version", nullable(a.Version), "serverUuid", uuid, "teamId", nullable(team))}, err
	},
	"SentinelSynchronized": serverOnly,
	"ServerPatchCheckFinished": func(_ context.Context, _ *live.Deps, a arguments) (event, error) {
		return event{a.team(), apiwrite.M("serverUuid", nullable(a.ServerUUID))}, nil
	},
	"ServerValidated": func(_ context.Context, _ *live.Deps, a arguments) (event, error) {
		return event{a.team(), apiwrite.M("teamId", nullable(a.TeamID), "serverUuid", nullable(a.ServerUUID))}, nil
	},
	"TransferFinishChanged": serverOnly,
}

var errArgument = errors.New("the event has no model")

func (a arguments) team() string { return channel(a.TeamID) }

func channel(team *int64) string {
	if team == nil {
		return ""
	}
	return "team." + strconv.FormatInt(*team, 10)
}

func nullable[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func teamOnly(_ context.Context, _ *live.Deps, a arguments) (event, error) {
	return event{a.team(), apiwrite.M("teamId", nullable(a.TeamID))}, nil
}

func serverOnly(ctx context.Context, d *live.Deps, a arguments) (event, error) {
	team, uuid, err := server(ctx, d, a)
	return event{channel(team), apiwrite.M("serverUuid", uuid, "teamId", nullable(team))}, err
}

// server loads the server argument, also when it is soft-deleted, like SerializesModels.
func server(ctx context.Context, d *live.Deps, a arguments) (team *int64, uuid string, err error) {
	if a.Server == nil {
		return nil, "", live.Fail(errArgument)
	}
	err = d.DB.QueryRowContext(ctx, "SELECT team_id, uuid FROM servers WHERE id = $1", a.Server.ID).Scan(&team, &uuid)
	return team, uuid, missing(err)
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return live.ErrMissingModel
	}
	return err
}
