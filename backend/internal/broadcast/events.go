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
	"app/internal/phpserialize"
	"app/models"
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

	ApplicationUUID string          `json:"applicationUuid"`
	Message         string          `json:"message"`
	ResourceType    *string         `json:"resourceType"`
	ResourceID      json.RawMessage `json:"resourceId"` // A number, a text or null.
	Hostname        string          `json:"hostname"`
	Successful      bool            `json:"successful"`
	Credential      string          `json:"credential"`
	Conflict        json.RawMessage `json:"conflict"`
}

// sealed is broadcastWith() of an event that also reaches members without access to the resource: only Coolify can read
// the data, with decrypt().
func (a arguments) sealed(d *live.Deps, data *apiwrite.Map) (event, error) {
	payload := d.Key.EncryptString(phpserialize.From(data).Encode())
	return event{a.team(), apiwrite.M("payload", payload)}, nil
}

func decoded(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	value, err := apiwrite.Decode(raw)
	if err != nil {
		return nil, live.Fail(err)
	}
	return value, nil
}

type builder func(ctx context.Context, d *live.Deps, a arguments) (event, error)

// events has the events that a page can receive.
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
	"ApplicationStopFailed": func(_ context.Context, d *live.Deps, a arguments) (event, error) {
		return a.sealed(d, apiwrite.M("teamId", nullable(a.TeamID), "applicationUuid", a.ApplicationUUID, "message", a.Message))
	},
	"DnsRecordConfigurationFinished": func(_ context.Context, d *live.Deps, a arguments) (event, error) {
		resource, err := decoded(a.ResourceID)
		if err != nil {
			return event{}, err
		}
		conflict, err := decoded(a.Conflict)
		if err != nil {
			return event{}, err
		}
		return a.sealed(d, apiwrite.M("teamId", nullable(a.TeamID), "resourceType", nullable(a.ResourceType), "resourceId", resource, "hostname", a.Hostname,
			"successful", a.Successful, "credential", a.Credential, "message", a.Message, "conflict", conflict))
	},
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
	row, err := models.Find[models.Server](models.WithTrashed(d.Write.Context(ctx)), a.Server.ID)
	if err != nil {
		return nil, "", err
	}
	if row == nil {
		return nil, "", live.ErrMissingModel
	}
	id := row.TeamID
	return &id, row.UUID, nil
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return live.ErrMissingModel
	}
	return err
}
