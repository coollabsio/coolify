package ops

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerstatus"
	"app/internal/databaseimport"
	"app/internal/handoff"
	"app/internal/imagescan"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
)

const (
	tunnelChecks   = 3
	tunnelInterval = 5 * time.Second
)

// The events that the end of a remote process sends, with their listener.
func init() {
	live.RegisterEvent("DatabaseImportFinished", finished(databaseimport.Finished), live.Options{
		Tries: 3, Backoff: []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second},
	})
	live.RegisterEvent("ServiceStartFinished", finished(serviceStarted))
	live.RegisterEvent("CloudflareTunnelChanged", finished(tunnelChanged))
	live.RegisterEvent("ServerPackagesUpdateFinished", finished(packagesUpdated))
}

// finished gives the data of the event to its listener. Data that is not an object has nothing to do.
func finished(listener func(context.Context, *live.Deps, *apiwrite.Map) error) live.Job {
	return func(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
		args, err := apiwrite.Decode(raw)
		if err != nil {
			return live.Fail(err)
		}
		event, _ := args.(*apiwrite.Map)
		data, _ := event.Get("data").(*apiwrite.Map)
		if data == nil {
			return nil
		}
		return listener(ctx, d, data)
	}
}

// find reads a row that is not in the trash. It is nil when it is gone, or when the value is not an ID.
func find(ctx context.Context, d *live.Deps, kind, where string, args ...any) (record *apiwrite.Record, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		record, err = u.Load(kind, where, args...)
		return err
	})
	return record, err
}

// loadServer is nil for a server that is gone.
func loadServer(ctx context.Context, d *live.Deps, id int64) (*serverstate.Server, error) {
	server, err := serverstate.Load(ctx, d.DB, id)
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, nil
	}
	return server, err
}

// serviceStarted is RefreshServiceStatusAfterStart. It ignores a service of another team.
func serviceStarted(ctx context.Context, d *live.Deps, data *apiwrite.Map) error {
	id, team := apiwrite.Int(data.Get("service_id")), data.Get("team_id")
	if team == nil {
		return nil
	}
	service, err := find(ctx, d, "service", `id=$1 AND environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$2)`, id, apiwrite.Int(team))
	if err != nil || service == nil {
		return err
	}
	env := envOf(d)
	var channel any
	server, err := loadServer(ctx, d, apiwrite.Int(service.Raw("server_id")))
	if err != nil {
		return err
	}
	if server != nil {
		channel = server.TeamID
		if err := containerstatus.RefreshService(ctx, env, server, id); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("ops: cannot refresh the status of the started service %s: %v", service.UUID(), err)
		}
	}
	return env.Push(ctx, `App\Events\ServiceStatusChanged`, handoff.Args{"teamId": channel})
}

// tunnelChanged is CloudflareTunnelChangedNotification: it uses the tunnel for SSH after cloudflared is healthy.
func tunnelChanged(ctx context.Context, d *live.Deps, data *apiwrite.Map) error {
	if data.Get("server_id") == nil || data.Get("team_id") == nil {
		return nil
	}
	row, err := find(ctx, d, "server", "id=$1 AND team_id=$2", apiwrite.Int(data.Get("server_id")), apiwrite.Int(data.Get("team_id")))
	if err != nil || row == nil {
		return err
	}
	server, err := loadServer(ctx, d, row.ID())
	if err != nil || server == nil || server.IsTransferredAway() {
		return err
	}
	env := envOf(d)
	for check := 1; ; check++ {
		out, err := d.Remote.Run(ctx, server.Server, []string{`docker inspect coolify-cloudflared | jq -e ".[0].State.Health.Status == \"healthy\""`}, remote.Opts{IgnoreErrors: true, Short: true})
		if err != nil {
			return err
		}
		if out.Text == "true" {
			break
		}
		if check == tunnelChecks {
			log.Printf("ops: cloudflared of server %d is not healthy", server.ID)
			return nil
		}
		if err := d.Remote.Sleep(ctx, tunnelInterval); err != nil {
			return err
		}
	}
	if err := env.UpdateSettings(ctx, server, apiwrite.M("is_cloudflare_tunnel", true)); err != nil {
		return err
	}
	if domain := data.Get("ssh_domain"); !apiwrite.Blank(domain) && row.Raw("ip") != domain {
		if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			row, err := u.Load("server", "id=$1", server.ID)
			if err != nil || row == nil {
				return err
			}
			if err := row.Set("ip", domain); err != nil {
				return err
			}
			return u.Save(row)
		}); err != nil {
			return err
		}
	}
	return env.Push(ctx, `App\Events\CloudflareTunnelConfigured`, handoff.Args{"teamId": server.TeamID})
}

// packagesUpdated is FinishServerPackagesUpdate: it audits the result, and checks the packages again.
func packagesUpdated(ctx context.Context, d *live.Deps, data *apiwrite.Map) error {
	row, err := find(ctx, d, "server", "uuid=$1", apiwrite.String(data.Get("server_uuid")))
	if err != nil || row == nil {
		return err
	}
	packages := data.Get("packages")
	if list, _ := packages.([]any); len(list) == 0 {
		packages = "all"
	}
	if data.Get("action") == "remove_unused" {
		packages = "unused"
	}
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var id, code, status any
		rows, err := u.Tx.QueryContext(ctx, `SELECT id, properties->'exitCode', properties->>'status' FROM activity_log WHERE properties->>'type_uuid'=$1 ORDER BY id LIMIT 1`, apiwrite.String(data.Get("update_id")))
		if err != nil {
			return err
		}
		defer rows.Close()
		if rows.Next() {
			var number int64
			var exit, text *string
			if err := rows.Scan(&number, &exit, &text); err != nil {
				return err
			}
			id = number
			if exit != nil {
				if code, err = apiwrite.Decode([]byte(*exit)); err != nil {
					return err
				}
			}
			if text != nil {
				status = *text
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		result, level := "failed", "error"
		if status == "finished" {
			result, level = "success", "info"
		}
		return u.Audit("ui.server.packages_update_finished", apiwrite.M("team_id", row.Raw("team_id"), "server_uuid", row.UUID(), "server_name", row.Get("name"),
			"packages", packages, "package_manager", data.Get("package_manager"), "activity_id", id, "result", result, "exit_code", code,
			"actor_id", data.Get("actor_id"), "actor_name", data.Get("actor_name"), "actor_email", data.Get("actor_email")), level)
	}); err != nil {
		return err
	}
	server, err := loadServer(ctx, d, row.ID())
	if err != nil || server == nil {
		return err
	}
	env := envOf(d)
	if err := env.Cache.PutValue(ctx, "server-patch-check-running:"+server.UUID, true, 15*time.Minute); err != nil {
		return err
	}
	if err := env.Push(ctx, `App\Jobs\ServerPatchCheckJob`, handoff.Args{"server": handoff.Model("Server", server.ID), "manual": true}); err != nil {
		return err
	}
	if enabled, err := imagescan.Enabled(ctx, d.DB, server.ID); err != nil || !enabled || server.IsTransferredAway() || !env.Functional(server) {
		return err
	}
	return imagescan.RequestHostScan(ctx, env, server)
}
