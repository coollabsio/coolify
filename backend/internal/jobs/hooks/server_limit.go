package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
)

func init() {
	backoff := 3 * time.Second
	if os.Getenv("APP_ENV") == "local" {
		backoff = time.Second
	}
	live.Register("ServerLimitCheckJob", checkServerLimit, live.Options{Tries: 4, Backoff: []time.Duration{backoff}})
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
	var servers []*apiwrite.Record
	excess := 0
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		record, err := first(u.List("team", "id", "id=$1", team))
		if err != nil {
			return err
		}
		if record == nil {
			return live.ErrMissingModel
		}
		// A server that moved to another instance uses no slot.
		servers, err = u.List("server", "id", "team_id=$1 AND (server_metadata#>>'{transfer,status}') IS DISTINCT FROM 'transferred'", team)
		if err != nil || !d.Instance.Cloud || team == 0 {
			return err
		}
		limit := int64(defaultServerLimit)
		if custom := record.Raw("custom_server_limit"); custom != nil {
			limit = apiwrite.Int(custom)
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
		slices.SortStableFunc(servers, func(a, b *apiwrite.Record) int { return strings.Compare(b.Text("created_at"), a.Text("created_at")) })
		servers = servers[:min(excess, len(servers))]
	}
	for _, server := range servers {
		if err := setForceDisabled(ctx, d, team, server, disable); err != nil {
			return err
		}
	}
	return nil
}

func setForceDisabled(ctx context.Context, d *live.Deps, team int64, server *apiwrite.Record, disable bool) error {
	changed := false
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := first(u.List("server_setting", "id", "server_id=$1", server.ID()))
		if err != nil {
			return err
		}
		if settings == nil {
			return errors.New("a server has no settings")
		}
		// PHP saves a disabled server again and repeats its notification.
		if changed = disable || apiwrite.Bool(settings.Get("force_disabled")); !changed {
			return nil
		}
		if err := settings.Set("force_disabled", disable); err != nil {
			return err
		}
		return u.Save(settings)
	})
	if err != nil || !changed {
		return err
	}
	class := `App\Notifications\Server\ForceEnabled`
	if disable {
		class = `App\Notifications\Server\ForceDisabled`
		if err := d.Remote.DeleteKey("id.root@" + server.UUID()); err != nil {
			return err
		}
	}
	return d.Queue.Push(ctx, handoff.Job{Class: class, Args: handoff.Args{"notifiable": handoff.Model("Team", team), "server": handoff.Model("Server", server.ID())}})
}
