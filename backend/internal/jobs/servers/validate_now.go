package servers

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/jobs/cloud"
	"app/internal/live"
	"app/internal/serversetup"
	"app/internal/serverstate"
)

func init() { live.RegisterAction(`Server\ValidateServer`, validateOnly) }

// stopped has the states of a cloud server that end a validation, by the column of its ID.
var stopped = []struct {
	column, status, name string
	states               []string
}{
	{"hetzner_server_id", "hetzner_server_status", "", []string{"initializing", "starting", "stopping", "off", "deleting", "rebuilding", "migrating"}},
	{"vultr_instance_id", "", "Vultr instance", []string{"stopped", "suspended", "deleted"}},
	{"digitalocean_droplet_id", "", "DigitalOcean droplet", []string{"off", "archive", "deleted"}},
	{"hostinger_virtual_machine_id", "", "Hostinger VPS", []string{"stopping", "stopped", "suspending", "suspended", "destroying", "destroyed", "error"}},
}

// validateOnly is the action ValidateServer: it checks a server and installs nothing. The reason of a refusal is in the
// validation logs and is the error of the job.
func validateOnly(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	if server.IsTransferredAway() {
		const reason = "This server was transferred to another Coolify instance and cannot be revalidated here."
		return errors.Join(env.Save(ctx, d.DB, server, apiwrite.M("validation_logs", reason, "is_validating", false), nil), errors.New(reason))
	}
	if dockerconf.Dev() && server.ID == 0 {
		return live.ErrRunInPHP
	}
	machine, err := record(ctx, d, server.ID)
	if err != nil {
		return err
	}
	if machine.Raw("validation_logs") != nil {
		if err := env.Save(ctx, d.DB, server, apiwrite.M("validation_logs", nil), nil); err != nil {
			return err
		}
	}
	reason, err := cloudProblem(ctx, d, server, machine)
	if err == nil && reason == "" {
		reason, err = setupProblem(ctx, serversetup.Setup{Env: env, Server: server})
	}
	if err != nil || reason == "" {
		return err
	}
	if err := env.Save(ctx, d.DB, server, apiwrite.M("validation_logs", serversetup.CleanLogs(reason)), nil); err != nil {
		return err
	}
	return errors.New(reason)
}

func record(ctx context.Context, d *live.Deps, server int64) (machine *apiwrite.Record, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.ListTrashed("server", "id", "id=$1", server)
		if err == nil && len(rows) == 0 {
			err = live.ErrMissingModel
		}
		if err == nil {
			machine = rows[0]
		}
		return err
	})
	return machine, err
}

func cloudProblem(ctx context.Context, d *live.Deps, server *serverstate.Server, machine *apiwrite.Record) (string, error) {
	for _, kind := range stopped {
		if !apiwrite.Bool(machine.Raw(kind.column)) {
			continue
		}
		answer, err := cloud.RefreshState(ctx, d, server)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil && kind.name != "" {
			return "", err
		}
		if err != nil {
			// The provider can be down or the token revoked. The checks over SSH still decide.
			log.Printf("could not refresh the Hetzner status of server %d before the validation", server.ID)
		} else if answer == nil && kind.status != "" && machine.Raw("cloud_provider_token_id") == nil {
			answer = machine.Raw(kind.status)
		}
		status := apiwrite.String(answer)
		for _, state := range kind.states {
			if status == state {
				return cloudRefusal(kind.name, status), nil
			}
		}
	}
	return "", nil
}

func cloudRefusal(name, status string) string {
	switch {
	case name == "" && status == "off":
		return "Hetzner server is off. Power it on before validating."
	case name == "":
		return "Hetzner server is " + status + ". Wait until it is running, then validate."
	case status == "deleted":
		return name + " is deleted or no longer accessible. Relink this server before validating."
	}
	return name + " is " + status + ". Power it on before validating."
}

func setupProblem(ctx context.Context, setup serversetup.Setup) (string, error) {
	problem, err := setup.Env.ValidateConnection(ctx, setup.Server)
	if err != nil {
		return "", err
	}
	if problem != "" {
		return `Server is not reachable. Please validate your configuration and connection.<br>Check this <a target="_blank" class="text-black underline dark:text-white" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br><div class="text-error">Error: ` + serversetup.EscapeHTML(problem) + `</div>`, nil
	}
	system, err := setup.System(ctx)
	if err != nil {
		return "", err
	}
	if system == "" {
		return serversetup.UnsupportedSystem, nil
	}
	missing, err := setup.MissingCommands(ctx)
	if err != nil {
		return "", err
	}
	if len(missing) > 0 {
		return "Prerequisites (" + strings.Join(missing, ", ") + ") are not installed. Please install them before continuing or use the validation with installation endpoint.", nil
	}
	hasDocker, err := setup.HasDocker(ctx)
	if err != nil {
		return "", err
	}
	hasCompose, err := setup.HasCompose(ctx)
	if err != nil {
		return "", err
	}
	if !hasDocker || !hasCompose {
		return `Docker Engine is not installed. Please install Docker manually before continuing: <a target="_blank" class="text-black underline dark:text-white" href="https://docs.docker.com/engine/install/#server">documentation</a>.`, nil
	}
	return setup.CheckVersion(ctx)
}
