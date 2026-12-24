package servers

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/proxy"
	"app/internal/serversetup"
	"app/internal/serverstate"
)

const maxInstalls = 3 // ValidateAndInstallServerJob::$maxTries

func init() {
	live.Register("ValidateAndInstallServerJob", validateServer, live.Options{Timeout: 10 * time.Minute})
}

func validateServer(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ NumberOfTries int }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	// The result of a validation: the text for the user, or "" to keep the last one.
	finish := func(message string) error {
		columns := apiwrite.M("is_validating", false)
		if message != "" {
			columns = apiwrite.M("validation_logs", serversetup.CleanLogs(message), "is_validating", false)
		}
		return env.Save(ctx, d.DB, server, columns, nil)
	}
	if server.IsTransferredAway() {
		return finish("This server was transferred to another Coolify instance and cannot be revalidated here.")
	}
	if dockerconf.Dev() && server.ID == 0 {
		return live.ErrRunInPHP
	}
	if server.ProxyShouldRun() {
		// The proxy starts at the end, when it is too late to hand the job to PHP.
		if server.IsSwarm() {
			return live.ErrRunInPHP
		}
		if err := withProxy(ctx, d, server.ID, (*proxy.Proxy).CheckStart); err != nil {
			return err
		}
	}
	message, valid, err := validate(ctx, d, env, server, args.NumberOfTries, finish)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return finish("An error occurred during validation: " + serversetup.EscapeHTML(err.Error()))
	}
	if message != "" {
		return finish(message)
	}
	if !valid || !server.ProxyShouldRun() {
		return nil
	}
	// The server is valid also when its proxy cannot start, for example because another process uses port 80.
	if err := startProxy(ctx, d, env, server); err != nil && ctx.Err() == nil {
		log.Printf("the proxy of server %d cannot start after the validation: %v", server.ID, err)
	}
	return ctx.Err()
}

// validate gives a message for a server that is not valid. Without one, valid is false when it started an installation
// and queued the next validation.
func validate(ctx context.Context, d *live.Deps, env *serverstate.Env, server *serverstate.Server, tries int, finish func(string) error) (message string, valid bool, err error) {
	if err := env.Save(ctx, d.DB, server, apiwrite.M("is_validating", true), nil); err != nil {
		return "", false, err
	}
	setup := serversetup.Setup{Env: env, Server: server}
	again := func(install func(context.Context) error) error {
		if err := install(ctx); err != nil {
			return err
		}
		return d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\ValidateAndInstallServerJob`, Delay: serversetup.Retry,
			Args: handoff.Args{"server": handoff.Model("Server", server.ID), "numberOfTries": tries + 1}})
	}
	problem, err := env.ValidateConnection(ctx, server)
	if err != nil {
		return "", false, err
	}
	if problem != "" {
		return `Server is not reachable. Please validate your configuration and connection.<br>Check this <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br>Error: ` + serversetup.EscapeHTML(problem), false, nil
	}
	system, err := setup.System(ctx)
	if err != nil {
		return "", false, err
	}
	if system == "" {
		return serversetup.UnsupportedSystem, false, nil
	}
	missing, err := setup.MissingCommands(ctx)
	if err != nil {
		return "", false, err
	}
	if len(missing) > 0 {
		if tries >= maxInstalls {
			return "Prerequisites (" + strings.Join(missing, ", ") + ") could not be installed after 3 attempts. Please install them manually before continuing.", false, nil
		}
		return "", false, again(setup.InstallCommands)
	}
	hasDocker, err := setup.HasDocker(ctx)
	if err != nil {
		return "", false, err
	}
	hasCompose, err := setup.HasCompose(ctx)
	if err != nil {
		return "", false, err
	}
	if !hasDocker || !hasCompose {
		if tries >= maxInstalls {
			return `Docker Engine could not be installed after 3 attempts. Please install Docker manually before continuing: <a target="_blank" class="underline" href="https://docs.docker.com/engine/install/#server">documentation</a>.`, false, nil
		}
		return "", false, again(setup.InstallDocker)
	}
	if problem, err = setup.CheckVersion(ctx); err != nil || problem != "" {
		return problem, false, err
	}
	if err := finish(""); err != nil {
		return "", false, err
	}
	if err := setup.SaveMetadata(ctx); err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		log.Printf("cannot read the details of server %d: %v", server.ID, err)
	}
	if err := env.Push(ctx, `App\Events\ServerValidated`, handoff.Args{"teamId": server.TeamID, "serverUuid": server.UUID}); err != nil {
		return "", false, err
	}
	if err := env.ReachabilityChanged(ctx, server.ID); err != nil {
		return "", false, err
	}
	if server.SentinelEnabled() {
		err = env.Push(ctx, `App\Jobs\CheckAndStartSentinelJob`, handoff.Args{"server": handoff.Model("Server", server.ID)})
	}
	return "", true, err
}

func withProxy(ctx context.Context, d *live.Deps, server int64, run func(*proxy.Proxy) error) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		records, err := u.ListTrashed("server", "id", "id=$1", server)
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return live.ErrMissingModel
		}
		p, err := proxy.Open(u, records[0])
		if err != nil {
			return err
		}
		return run(p)
	})
}

func startProxy(ctx context.Context, d *live.Deps, env *serverstate.Env, server *serverstate.Server) error {
	start := false
	err := withProxy(ctx, d, server.ID, func(p *proxy.Proxy) (err error) {
		if start, err = p.ShouldStart(true); err != nil || !start {
			return err
		}
		return p.EnsureNetworks()
	})
	if err != nil || !start {
		return err
	}
	return env.Push(ctx, `App\Actions\Proxy\StartProxy`, handoff.Args{"server": handoff.Model("Server", server.ID)})
}
