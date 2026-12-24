package servers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/serverstate"
	"app/internal/serverupdates"
)

func init() {
	live.Register("ServerPatchCheckJob", checkPatches, live.Options{Tries: 1, Timeout: 10 * time.Minute, Overlap: oneAtATime("server-patch-check-", 10*time.Minute)})
	live.Register("ServerAutoSecurityUpdatesCheckJob", checkSecurityRun, live.Options{Tries: 1, Timeout: 2 * time.Minute, Overlap: oneAtATime("server-auto-security-updates-check-", 2*time.Minute)})
}

// updateSettings are the settings of a server that the update checks need.
type updateSettings struct {
	problem   string // patch_check_error
	automatic bool
	time      string
	manager   any
	lastRun   *apiwrite.Map // Nil when no check saved a run yet.
}

func loadUpdateSettings(ctx context.Context, d *live.Deps, server *serverstate.Server) (updateSettings, error) {
	var s updateSettings
	var result, lastRun []byte
	err := d.DB.QueryRowContext(ctx, `SELECT coalesce(patch_check_error, ''), is_auto_security_updates_enabled, coalesce(auto_security_updates_time, ''), patch_check_result, auto_security_updates_last_run
		FROM server_settings WHERE id = $1`, server.Settings.ID).Scan(&s.problem, &s.automatic, &s.time, &result, &lastRun)
	if err != nil {
		return s, err
	}
	if value, _ := apiwrite.Decode(result); value != nil {
		saved, _ := value.(*apiwrite.Map)
		s.manager = saved.Get("package_manager")
	}
	if value, _ := apiwrite.Decode(lastRun); value != nil {
		if s.lastRun, _ = value.(*apiwrite.Map); s.lastRun == nil {
			s.lastRun = apiwrite.M() // An empty run is a list in JSON.
		}
	}
	return s, nil
}

func checkPatches(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Manual bool }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	err = patches(ctx, d, env, server, args.Manual)
	if errors.Is(err, serverupdates.ErrRunInPHP) {
		return runInPHP(ctx, d, "ServerPatchCheckJob", handoff.Args{"server": handoff.Model("Server", server.ID), "manual": args.Manual})
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		log.Printf("the patch check of server %d failed: %v", server.ID, err)
		err = savePatchResult(ctx, d, server, apiwrite.M("error", err.Error()))
	}
	return errors.Join(err, env.Cache.Forget(ctx, "server-patch-check-running:"+server.UUID),
		env.Push(ctx, `App\Events\ServerPatchCheckFinished`, handoff.Args{"teamId": server.TeamID, "serverUuid": server.UUID}))
}

func patches(ctx context.Context, d *live.Deps, env *serverstate.Env, server *serverstate.Server, manual bool) error {
	if server.IsTransferredAway() {
		return nil
	}
	if !env.Functional(server) {
		if manual {
			return savePatchResult(ctx, d, server, apiwrite.M("error", "Server is not reachable or not ready."))
		}
		return nil
	}
	settings, err := loadUpdateSettings(ctx, d, server)
	if err != nil {
		return err
	}
	result, err := serverupdates.Check(ctx, env, server)
	if err != nil {
		return err
	}
	if err := savePatchResult(ctx, d, server, result); err != nil {
		return err
	}
	notify := func() error {
		return env.Notify(ctx, server.TeamID, `Server\ServerPatchCheck`, handoff.Args{"server": handoff.Model("Server", server.ID), "patchData": result})
	}
	if result.Get("error") != nil {
		// Only the first failed check tells the team.
		if strings.TrimSpace(settings.problem) == "" {
			return notify()
		}
		return nil
	}
	manager := result.Get("package_manager")
	automatic := settings.automatic && serverupdates.Automatic(manager)
	if automatic {
		if err := serverupdates.EnsureConfigured(ctx, env, server, manager, settings.time); ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			log.Printf("cannot configure the automatic security updates of server %d again: %v", server.ID, err)
		}
	}
	count := apiwrite.Int(result.Get("total_updates"))
	if security := result.Get("security_updates"); automatic && security != nil {
		// The next automatic run installs the security updates.
		count -= apiwrite.Int(security)
	}
	if manual || count <= 0 {
		return nil
	}
	return notify()
}

func savePatchResult(ctx context.Context, d *live.Deps, server *serverstate.Server, result *apiwrite.Map) error {
	var problem sql.NullString
	var saved any = result
	if value := result.Get("error"); value != nil {
		problem = sql.NullString{String: apiwrite.String(value), Valid: true}
		known := apiwrite.M()
		for _, key := range result.Keys() {
			if key == "osId" || key == "package_manager" {
				known.Set(key, result.Get(key))
			}
		}
		if saved = known; known.Len() == 0 {
			saved = []any{}
		}
	}
	text, err := apiwrite.Encode(saved)
	if err != nil {
		return err
	}
	_, err = d.DB.ExecContext(ctx, `UPDATE server_settings SET patch_check_result = $2, patch_check_error = $3, patch_checked_at = $4, updated_at = $4 WHERE id = $1`,
		server.Settings.ID, string(text), problem, d.Now().UTC().Format(time.DateTime))
	return err
}

// checkSecurityRun tells the team about a new run of the automatic security updates that installed packages or failed.
func checkSecurityRun(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	settings, err := loadUpdateSettings(ctx, d, server)
	if err != nil {
		return err
	}
	if !settings.automatic || !serverupdates.Automatic(settings.manager) || server.IsTransferredAway() || !env.Functional(server) {
		return nil
	}
	run, err := serverupdates.LastRun(ctx, env, server, settings.manager)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		log.Printf("cannot read the last run of the automatic security updates of server %d: %v", server.ID, err)
		return nil
	}
	save := func(run any) error {
		return env.UpdateSettings(ctx, server, apiwrite.M("auto_security_updates_last_run", run))
	}
	if settings.lastRun == nil {
		if run == nil {
			return save([]any{})
		}
		return save(run)
	}
	if run == nil || run.Get("started_at") == settings.lastRun.Get("started_at") {
		return nil
	}
	if err := save(run); err != nil {
		return err
	}
	ref := handoff.Model("Server", server.ID)
	installed := len(run.Get("packages").([]any)) > 0
	if installed {
		if err := env.Push(ctx, `App\Jobs\ServerPatchCheckJob`, handoff.Args{"server": ref, "manual": true}); err != nil {
			return err
		}
	}
	if !installed && run.Get("failed") != true {
		return nil
	}
	return env.Notify(ctx, server.TeamID, `Server\AutomaticSecurityUpdatesFinished`, handoff.Args{"server": ref, "run": run})
}
