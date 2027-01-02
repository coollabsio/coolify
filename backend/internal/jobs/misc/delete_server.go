package misc

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/models"
)

func init() {
	live.RegisterAction(`Server\DeleteServer`, deleteServer)
}

type serverDeletion struct {
	ServerID                  int64 `json:"serverId"`
	DeleteFromHetzner         bool
	HetznerServerID           *int64 `json:"hetznerServerId"`
	CloudProviderTokenID      *int64 `json:"cloudProviderTokenId"`
	TeamID                    *int64 `json:"teamId"`
	DeleteFromVultr           bool
	VultrInstanceID           *string `json:"vultrInstanceId"`
	DeleteFromDigitalOcean    bool
	DigitalOceanDropletID     *int64 `json:"digitalOceanDropletId"`
	DeleteFromHostinger       bool
	HostingerVirtualMachineID *int64 `json:"hostingerVirtualMachineId"`
	RemoveResourcesFromServer bool
}

func deleteServer(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := serverDeletion{RemoveResourcesFromServer: true}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return args.run(ctx, d)
}

// DeleteServer deletes a server and its resources from Coolify, and from the server itself when fromServer is set. A cloud
// server stays at its provider.
func DeleteServer(ctx context.Context, d *live.Deps, id int64, fromServer bool) error {
	return serverDeletion{ServerID: id, RemoveResourcesFromServer: fromServer}.run(ctx, d)
}

func (args serverDeletion) run(ctx context.Context, d *live.Deps) error {
	// An earlier deletion in PHP can have stopped after it deleted the settings, which every step here reads.
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		incomplete, err := u.Exists("servers s WHERE id=$1 AND NOT EXISTS (SELECT 1 FROM server_settings WHERE server_id=s.id)", args.ServerID)
		if err != nil || !incomplete {
			return err
		}
		_, err = models.Create[models.ServerSetting](u.Ctx, apiwrite.M("server_id", args.ServerID))
		return err
	}); err != nil {
		return err
	}
	server, err := stopping.LoadServer(ctx, d.DB, args.ServerID, true)
	if err != nil {
		return err
	}
	if server != nil && server.IsTransferredAway() {
		// Another Coolify instance manages the cloud server.
		args.DeleteFromHetzner, args.DeleteFromVultr, args.DeleteFromDigitalOcean, args.DeleteFromHostinger = false, false, false, false
	}
	complete := true
	if server != nil {
		// Before the cloud server is deleted, while the containers can still be removed. A deleted cloud server takes its
		// containers with it, and another instance runs those of a transferred server.
		cloud := args.DeleteFromHetzner || args.DeleteFromVultr || args.DeleteFromDigitalOcean || args.DeleteFromHostinger
		if complete, err = deleteResources(ctx, d, server, args.RemoveResourcesFromServer && !cloud && !server.IsTransferredAway()); err != nil {
			return err
		}
		if !server.IsTransferredAway() && !args.DeleteFromHetzner && !args.DeleteFromVultr && !args.DeleteFromDigitalOcean {
			if err := stopSentinel(ctx, d, server); err != nil {
				return err
			}
		}
	}
	if err := args.deleteCloudServers(ctx, d); err != nil {
		return err
	}
	// Without all resources deleted, the server stays in the trash, so no resource is left without a server.
	// cleanup:stucked-resources retries it.
	if server == nil || !complete {
		return nil
	}
	if err := eraseServer(ctx, d, server); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		warn("cannot delete server %d from Coolify: %v", server.ID, err)
	}
	return nil
}

// resourceModels are the resources in the order of primaryResources().
var resourceModels = []string{"Application", "StandalonePostgresql", "StandaloneRedis", "StandaloneMongodb", "StandaloneMysql", "StandaloneMariadb",
	"StandaloneKeydb", "StandaloneDragonfly", "StandaloneClickhouse", "StandaloneInfluxdb", "StandaloneSqlite", "Service"}

// deleteResources deletes the resources of a server one after the other. It reports false when one of them stays.
func deleteResources(ctx context.Context, d *live.Deps, s *stopping.Server, fromServer bool) (bool, error) {
	options := defaultDeletion
	options.DockerCleanup, options.DeleteFromCoolifyOnly = false, !fromServer
	var targets []*target
	for _, model := range resourceModels {
		where := sqltext.SQL(apiwrite.OnServer)
		switch model {
		case "Service":
			where = `server_id=$1`
		case "StandalonePostgresql":
			where += ` AND id<>0` // The database of Coolify itself.
		}
		ids, err := apiwrite.Column[int64](ctx, d.DB, `SELECT id FROM `+sqltext.Name(stopping.Tables[model])+` WHERE deleted_at IS NULL AND `+where+` ORDER BY id`, s.ID)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			t, err := loadTarget(ctx, d, model, id, s)
			if err != nil {
				return false, err
			}
			targets = append(targets, t)
		}
	}
	complete := true
	for _, t := range targets {
		if err := t.delete(ctx, d, options); err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			complete = false
			warn("cannot delete %s %d of the deleted server %d: %v", t.Class, t.ID, s.ID, err)
		}
	}
	return complete, nil
}

// stopSentinel removes Sentinel. A Sentinel that keeps running would push to Coolify for a server that no longer exists.
func stopSentinel(ctx context.Context, d *live.Deps, s *stopping.Server) error {
	enabled, err := apiwrite.Column[bool](ctx, d.DB, `SELECT coalesce(is_sentinel_enabled, false) FROM server_settings WHERE id=$1`, s.Settings.ID)
	if err != nil || len(enabled) == 0 || !enabled[0] || !d.ServerEnv().Functional(s.Server) {
		return err
	}
	if _, err := d.Remote.Run(ctx, s.Server.Server, []string{"docker rm -f coolify-sentinel"}, remote.Opts{IgnoreErrors: true, Timeout: 30 * time.Second, MaxAttempts: 1}); err != nil {
		warn("cannot stop Sentinel on the deleted server %d", s.ID)
	}
	return ctx.Err()
}

// deleteCloudServers deletes the server at its provider, also when it is already gone from Coolify.
func (a serverDeletion) deleteCloudServers(ctx context.Context, d *live.Deps) error {
	var id, hetzner, droplet, machine, token *int64
	var vultr *string
	var team *int64
	if err := d.DB.QueryRowContext(ctx, `SELECT s.id, s.hetzner_server_id, s.vultr_instance_id, s.digitalocean_droplet_id, s.hostinger_virtual_machine_id, s.cloud_provider_token_id, s.team_id
 FROM (SELECT 1) x LEFT JOIN servers s ON s.id=$1`, a.ServerID).Scan(&id, &hetzner, &vultr, &droplet, &machine, &token, &team); err != nil {
		return err
	}
	hetzner, vultr, droplet, machine = or(a.HetznerServerID, hetzner), or(a.VultrInstanceID, vultr), or(a.DigitalOceanDropletID, droplet), or(a.HostingerVirtualMachineID, machine)
	token, team = or(a.CloudProviderTokenID, token), or(a.TeamID, team)
	needed := a.DeleteFromHetzner && set(hetzner) || a.DeleteFromVultr && vultr != nil && *vultr != "" && *vultr != "0" || a.DeleteFromDigitalOcean && set(droplet) || a.DeleteFromHostinger && set(machine)
	if !needed {
		return nil
	}
	// PHP also fails here: it reads the missing values from the server.
	if team == nil || id == nil && a.CloudProviderTokenID == nil {
		return errors.New("the server is gone, and the job has no token or team")
	}
	if a.DeleteFromHetzner && set(hetzner) {
		secret, err := cloudToken(ctx, d, "hetzner", "Hetzner", token, *team)
		if err == nil {
			err = cloudprovider.NewHetzner(d.HTTP, secret).DeleteServer(ctx, *hetzner)
		}
		// The server is deleted from Coolify also when Hetzner refuses.
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			warn("cannot delete Hetzner server %d of team %d", *hetzner, *team)
			if err := tellTeam(ctx, d, *team, `Server\HetznerDeletionFailed`, err, handoff.Args{"hetznerServerId": *hetzner}); err != nil {
				return err
			}
		}
	}
	// The other providers keep the server in the trash, from where cleanup:stucked-resources deletes it later.
	refused := func(provider, id string, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.Join(err, tellTeam(ctx, d, *team, `Server\CloudServerDeletionFailed`, err, handoff.Args{"provider": provider, "cloudServerId": id}))
	}
	if a.DeleteFromVultr && vultr != nil && *vultr != "" && *vultr != "0" {
		secret, err := cloudToken(ctx, d, "vultr", "Vultr", token, *team)
		if err == nil {
			err = cloudprovider.NewVultr(d.HTTP, secret).DeleteInstance(ctx, *vultr)
		}
		if err != nil {
			return refused("Vultr", *vultr, err)
		}
	}
	if a.DeleteFromDigitalOcean && set(droplet) {
		secret, err := cloudToken(ctx, d, "digitalocean", "DigitalOcean", token, *team)
		if err == nil {
			err = cloudprovider.NewDigitalOcean(d.HTTP, secret).DeleteDroplet(ctx, *droplet)
		}
		if err != nil {
			return refused("DigitalOcean", apiwrite.String(*droplet), err)
		}
	}
	if a.DeleteFromHostinger && set(machine) {
		if err := cancelHostinger(ctx, d, token, *team, *machine); err != nil {
			return refused("Hostinger", apiwrite.String(*machine), err)
		}
	}
	return nil
}

// cancelHostinger stops the renewal, so Hostinger deletes the machine at the end of the paid period.
func cancelHostinger(ctx context.Context, d *live.Deps, token *int64, team, machine int64) error {
	secret, err := cloudToken(ctx, d, "hostinger", "Hostinger", token, team)
	if err != nil {
		return err
	}
	hostinger := cloudprovider.NewHostinger(d.HTTP, secret)
	vps, err := hostinger.VirtualMachine(ctx, machine)
	if err != nil {
		return err
	}
	subscription := apiwrite.String(vps.Get("subscription_id"))
	if subscription == "" || subscription == "0" {
		return errors.New("The Hostinger VPS has no subscription.")
	}
	return hostinger.DisableAutoRenewal(ctx, subscription)
}

// tellTeam notifies a team that still exists about a cloud server that its provider did not delete.
func tellTeam(ctx context.Context, d *live.Deps, team int64, class string, cause error, args handoff.Args) error {
	known, err := models.Exists[models.Team](d.Write.Context(ctx), "id=$1", team)
	if err != nil || !known {
		return err
	}
	args["teamId"], args["errorMessage"] = team, remote.Redact(cause.Error(), nil, nil)
	return d.ServerEnv().Notify(ctx, team, class, args)
}

func or[T any](first, second *T) *T {
	if first != nil {
		return first
	}
	return second
}

func set(id *int64) bool { return id != nil && *id != 0 }

// cloudToken reads the given token of a team, or the first one of the team for the provider.
func cloudToken(ctx context.Context, d *live.Deps, provider, label string, id *int64, team int64) (string, error) {
	tokens, err := models.ListOwned[models.CloudProviderToken](d.Write.Context(ctx), team, "id", "provider=$2", provider)
	if err != nil {
		return "", err
	}
	if len(tokens) == 0 {
		return "", errors.New("No " + label + " token found for the server team.")
	}
	wanted := 0
	if id != nil {
		wanted = max(0, slices.IndexFunc(tokens, func(token *models.CloudProviderToken) bool { return token.ID == *id }))
	}
	return tokens[wanted].Token.Text(d.Key), nil
}

// eraseServer is the forceDelete() of a server.
func eraseServer(ctx context.Context, d *live.Deps, s *stopping.Server) error {
	class := `App\Models\Server`
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		e := &eraser{Unit: u}
		e.exec(`DELETE FROM standalone_dockers WHERE server_id=$1`, s.ID)
		e.exec(`DELETE FROM swarm_dockers WHERE server_id=$1`, s.ID)
		// The runners of a transferred server belong to the other instance now, so they stay registered at GitHub.
		if e.err == nil && !s.IsTransferredAway() {
			e.err = deregisterRunners(u, `server_id=$1`, s.ID)
		}
		e.exec(`DELETE FROM github_runner_executions WHERE server_id=$1`, s.ID)
		e.exec(`DELETE FROM github_runner_configs WHERE server_id=$1`, s.ID)
		e.exec(`DELETE FROM server_settings WHERE server_id=$1`, s.ID)
		e.exec(`DELETE FROM ssl_certificates WHERE server_id=$1`, s.ID)
		e.morphed("notification_throttles", "notifiable", class, s.ID)
		e.morphed("image_scan_policies", "scope", class, s.ID)
		e.exec(`DELETE FROM servers WHERE id=$1`, s.ID)
		e.morphed("stars", "starrable", class, s.ID)
		if e.err == nil {
			e.ClearSearchCache(s.TeamID)
		}
		for _, id := range e.ids(`SELECT id FROM application_deployment_queues WHERE server_id=$1 AND status='queued' ORDER BY id`, s.ID) {
			deployment, err := deploymentOf(u, id)
			if err == nil {
				err = models.Update(u.Ctx, deployment, apiwrite.M("status", deployqueue.Failed, "finished_at", u.Now()))
			}
			if err == nil {
				err = deployqueue.LogOf(deployment).Add(u, deployqueue.Entry{Text: "The server was deleted.", Error: true})
			}
			if err != nil {
				return err
			}
		}
		return e.err
	})
	if err == nil {
		d.Remote.DeleteStaleKnownHosts(ctx, s.UUID, "")
	}
	return err
}

// deregisterRunners removes the registered runners of the selected executions from GitHub.
func deregisterRunners(u *apiwrite.Unit, where sqltext.SQL, args ...any) error {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT github_app_id, runner_id FROM github_runner_executions WHERE status IN ('provisioning','idle','running') AND runner_id IS NOT NULL AND `+where+` ORDER BY id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var app *int64
		var runner int64
		if err := rows.Scan(&app, &runner); err != nil {
			return err
		}
		if app == nil {
			continue
		}
		job := handoff.Job{Class: `App\Jobs\DeregisterGithubRunnerJob`, Args: handoff.Args{"githubAppId": *app, "runnerId": runner}}
		u.AfterCommit(func(ctx context.Context) error { return u.Queue.Push(ctx, job) })
	}
	return rows.Err()
}
