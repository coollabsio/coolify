package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/models"
)

func init() {
	live.Register("ServerLimitCheckJob", checkServerLimit, live.Options{Tries: 4, Backoff: []time.Duration{3 * time.Second}, LocalBackoff: []time.Duration{time.Second}})
}

const defaultServerLimit = 2

func checkServerLimit(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Team handoff.ModelRef `json:"team"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	err := enforceServerLimit(ctx, d, args.Team.ID)
	if err != nil && !errors.Is(err, live.ErrMissingModel) {
		notify.Internal(ctx, d, "ServerLimitCheckJob failed with: "+err.Error())
	}
	return err
}

func enforceServerLimit(ctx context.Context, d *live.Deps, team int64) error {
	var servers []*models.Server
	excess := 0
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		record, err := models.Find[models.Team](u.Ctx, team)
		if err != nil {
			return err
		}
		if record == nil {
			return live.ErrMissingModel
		}
		// A server that moved to another instance uses no slot.
		servers, err = models.List[models.Server](u.Ctx, "id", "team_id=$1 AND (server_metadata#>>'{transfer,status}') IS DISTINCT FROM 'transferred'", team)
		if err != nil || !d.Instance.Cloud || team == 0 {
			return err
		}
		limit := int64(defaultServerLimit)
		if custom := record.CustomServerLimit; custom != nil {
			limit = *custom
		}
		excess = max(0, len(servers)-int(limit))
		return nil
	})
	if err != nil {
		return err
	}
	disable := excess > 0
	if disable {
		// The newest servers stop first.
		slices.SortStableFunc(servers, func(a, b *models.Server) int { return created(b).Compare(created(a)) })
		servers = servers[:min(excess, len(servers))]
	}
	for _, server := range servers {
		if err := setForceDisabled(ctx, d, team, server, disable); err != nil {
			return err
		}
	}
	return nil
}

func created(server *models.Server) time.Time {
	if server.CreatedAt == nil {
		return time.Time{}
	}
	return *server.CreatedAt
}

func setForceDisabled(ctx context.Context, d *live.Deps, team int64, server *models.Server, disable bool) error {
	changed := false
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := models.First[models.ServerSetting](u.Ctx, "id", "server_id=$1", server.ID)
		if err != nil {
			return err
		}
		if settings == nil {
			return errors.New("a server has no settings")
		}
		// PHP saves a disabled server again and repeats its notification.
		if changed = disable || settings.ForceDisabled; !changed {
			return nil
		}
		return models.Update(u.Ctx, settings, apiwrite.M("force_disabled", disable))
	})
	if err != nil || !changed {
		return err
	}
	class := `App\Notifications\Server\ForceEnabled`
	if disable {
		class = `App\Notifications\Server\ForceDisabled`
		if err := d.Remote.DeleteServerKey(server.UUID); err != nil {
			return err
		}
	}
	return d.Queue.Push(ctx, handoff.Job{Class: class, Args: handoff.Args{"notifiable": handoff.Model("Team", team), "server": handoff.Model("Server", server.ID)}})
}
