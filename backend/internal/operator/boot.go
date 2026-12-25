package operator

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/instanceupdate"
	"app/internal/jobs/messages"
	"app/internal/outbound"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/webauth"
)

func init() {
	add(Command{Name: "app:init", Help: "Cleanup instance related stuffs", Run: boot})
	add(Command{Name: "servers:close-data-directory", Input: "{--dry-run : List the servers without queuing jobs}",
		Help: "Queue closing /data/coolify to other users on every server with the root SSH user", Run: closeDataDirectories})
	add(Command{Name: "traefik:check-version", Help: "Check Traefik proxy versions on all servers and send notifications for outdated versions", Run: func(c *Console) error {
		c.Line("Checking Traefik versions on all servers...")
		if err := c.Queue.Push(c, handoff.Job{Class: `App\Jobs\CheckTraefikVersionJob`}); err != nil {
			return c.Fail("Failed to dispatch Traefik version check job: %v", err)
		}
		c.Line("Traefik version check job dispatched successfully.")
		c.Line("Notifications will be sent to teams with outdated Traefik versions.")
		return nil
	}})
}

// boot prepares the installation at each start of the container, before the workers and the schedule run. A failed step does
// not stop the next ones.
func boot(c *Console) error {
	c.try("Error in clearing the cache", c.clearCache)
	c.try("Could not compress the old log file", c.compressOldLog)
	c.try("Could not open the root setup window", func() error {
		var users bool
		if err := c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users)`).Scan(&users); err != nil || users {
			return err
		}
		return webauth.OpenSetupWindow(c, c.cache(), c.Now())
	})
	c.try("Could not pull templates from CDN", func() error { return messages.PullTemplates(c, c.Deps) })
	c.try("Could not fetch changelog from GitHub", func() error {
		err := c.Queue.Push(c, handoff.Job{Class: `App\Jobs\PullChangelog`})
		if err == nil {
			c.Line("Changelog fetch initiated")
		}
		return err
	})
	c.try("Error in pullHelperImage command", func() error { return c.Queue.Push(c, handoff.Job{Class: `App\Jobs\CheckHelperImageJob`}) })
	if c.Instance.Cloud {
		return c.Err()
	}

	c.try("Error in sending live signal", c.sendAliveSignal)
	c.savePublicAddresses()
	c.try("Could not check the automatic update result", func() error { return instanceupdate.CheckResult(c, c.Deps) })
	c.try("Error in replacing the slash in environment names", c.renameEnvironments)
	c.try("Error in restoring coolify db backup", c.restoreInstanceBackup)
	c.try("Error in updating user emails", c.lowerEmails)
	c.try("Error in updating traefik labels", func() error {
		_, err := c.DB.ExecContext(c, `UPDATE servers SET proxy=jsonb_set(proxy::jsonb,'{type}','"TRAEFIK"'),updated_at=$1 WHERE proxy->>'type'='TRAEFIK_V2' AND deleted_at IS NULL`, c.stamp())
		return err
	})
	c.removeUnusedNetworks()
	c.try("Error in cleanup:redis command", func() error { return c.call(cleanupRedis, "restart", "clear-locks") })
	c.try("Error in cleanup:names command", func() error { return c.call(cleanupNames) })
	// cleanup:stucked-resources removes the helper containers of deployments that do not run, so it comes after this.
	c.try("Could not cleanup inprogress deployments", c.failDeployments)
	c.try("Error in cleanup:stucked-resources command", func() error { return c.call(commandNamed("cleanup:stucked-resources").Run) })
	c.try("Could not cleanup interrupted database/service starts and database imports", func() error {
		count := 0
		err := c.Write.InTx(c, func(u *apiwrite.Unit) (err error) {
			count, err = databaseops.FailInterrupted(u)
			return err
		})
		if err == nil && count > 0 {
			c.Line("Marked %d interrupted database/service starts and database imports as failed", count)
		}
		return err
	})
	for _, table := range []struct{ name, title string }{{"scheduled_task_executions", "scheduled task"}, {"scheduled_database_backup_executions", "database backup"}} {
		c.try("Could not cleanup stuck "+table.title+" executions", func() error {
			result, err := c.DB.ExecContext(c, `UPDATE `+table.name+` SET status='failed',message='Marked as failed during Coolify startup - job was interrupted',finished_at=$1,updated_at=$1 WHERE status='running'`, c.stamp())
			if err != nil {
				return err
			}
			if count, _ := result.RowsAffected(); count > 0 {
				c.Line("Marked %d stuck %s executions as failed", count, table.title)
			}
			return nil
		})
	}
	c.try("Could not queue closing the data directory on servers", func() error { return c.call(closeDataDirectories) })
	c.try("Could not setup dynamic configuration", func() error {
		if localhost, err := c.ids(`SELECT id FROM servers WHERE id=0 AND deleted_at IS NULL`); err != nil || len(localhost) == 0 {
			return err
		}
		server, err := serverstate.Load(c, c.DB, 0)
		if err != nil {
			return err
		}
		return proxy.Files{Env: c.env(), Server: server}.SetupDashboard(c)
	})
	if value, ok := os.LookupEnv("AUTOUPDATE"); ok && value != "null" && value != "(null)" {
		c.try("Could not change the automatic update", func() error { return c.setAutoUpdate(on(value)) })
	}
	return c.Err()
}

// try prints the error of a step. Nothing runs after an interrupt.
func (c *Console) try(problem string, run func() error) {
	if c.Err() != nil {
		return
	}
	if err := run(); err != nil && c.Err() == nil {
		c.Line("%s: %v", problem, err)
	}
}

func commandNamed(name string) Command {
	for _, command := range commands {
		if command.Name == name {
			return command
		}
	}
	panic("unknown command " + name)
}

// compressOldLog packs the laravel.log of old releases, which wrote to one file.
func (c *Console) compressOldLog() (err error) {
	directory := filepath.Join(remote.ConfigFromEnv().StorageDir, "logs")
	old := filepath.Join(directory, "laravel.log")
	info, err := os.Lstat(old)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if info.Size() == 0 {
		return os.Remove(old)
	}
	source, err := os.Open(old)
	if err != nil {
		return err
	}
	defer source.Close()
	archive := filepath.Join(directory, "laravel-legacy-"+c.Now().UTC().Format("20060102-150405")+".log.gz")
	target, err := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(archive)
		}
	}()
	packed := gzip.NewWriter(target)
	_, err = io.Copy(packed, source)
	if err = cmpErr(err, packed.Close(), target.Close()); err != nil {
		return err
	}
	if err := os.Remove(old); err != nil {
		return err
	}
	c.Line("Compressed the old log file to %s", archive)
	return nil
}

func (c *Console) sendAliveSignal() error {
	var silent bool
	if err := c.DB.QueryRowContext(c, `SELECT coalesce((SELECT do_not_track FROM instance_settings WHERE id=0),true)`).Scan(&silent); err != nil || silent {
		return err
	}
	_, err := c.HTTP.Do(c, outbound.Request{Method: http.MethodGet, URL: "https://undead.coolify.io/v4/alive", Query: url.Values{"appId": {setting("APP_ID")}, "version": {c.Instance.Version}}})
	return err
}

// renameEnvironments removes the slash, which breaks the URL of an environment.
func (c *Console) renameEnvironments() error {
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		list, err := u.List("environment", "id", "strpos(name,'/')>0")
		for _, environment := range list {
			if err := environment.Set("name", strings.ReplaceAll(environment.Text("name"), "/", "-")); err != nil {
				return err
			}
			if err := u.Save(environment); err != nil {
				return err
			}
		}
		return err
	})
}

// restoreInstanceBackup brings back the database of Coolify itself, which a person can delete by mistake, with its backup.
func (c *Console) restoreInstanceBackup() error {
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		list, err := u.ListTrashed("standalone_postgresql", "id", "id=0 AND deleted_at IS NOT NULL")
		if err != nil || len(list) == 0 {
			return err
		}
		database := list[0]
		if err := database.Set("deleted_at", nil); err != nil {
			return err
		}
		if err := u.Save(database); err != nil {
			return err
		}
		if found, err := u.Exists("scheduled_database_backups WHERE database_id=0 AND database_type=$1", database.Model.Class); err != nil || found {
			return err
		}
		_, err = u.Create("scheduled_database_backup", apiwrite.M("enabled", true, "save_s3", false, "frequency", "0 0 * * *", "database_id", 0, "database_type", database.Model.Class, "team_id", 0))
		return err
	})
}

func (c *Console) lowerEmails() error {
	users, err := c.ids(`SELECT id FROM users WHERE email ~ '[A-Z]' ORDER BY id`)
	for _, id := range users {
		if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
			user, err := u.Load("user", "id=$1", id)
			if err != nil || user == nil {
				return err
			}
			if err := user.Set("email", user.Text("email")); err != nil {
				return err
			}
			return u.Save(user)
		}); err != nil {
			return err
		}
	}
	return err
}

// removeUnusedNetworks disconnects the proxy from networks that only it uses, and removes them.
func (c *Console) removeUnusedNetworks() {
	const problem = "Error in cleaning up unused networks from coolify proxy"
	var servers []int64
	c.try(problem, func() (err error) {
		servers, err = c.ids(`SELECT id FROM servers WHERE deleted_at IS NULL ORDER BY id`)
		return err
	})
	for _, id := range servers {
		c.try(problem, func() error {
			server, err := serverstate.Load(c, c.DB, id)
			if err != nil || !c.env().Functional(server) || !server.ProxyShouldRun() {
				return err
			}
			var unused []string
			if err := c.withProxy(id, func(p *proxy.Proxy) (err error) {
				unused, err = p.UnusedNetworks()
				return err
			}); err != nil {
				return err
			}
			var commands []string
			for _, network := range unused {
				if alone, err := c.onlyProxyUses(server, network); err != nil {
					return err
				} else if alone {
					commands = append(commands, "docker network disconnect "+quote(network)+" coolify-proxy >/dev/null 2>&1 || true", "docker network rm "+quote(network)+" >/dev/null 2>&1 || true")
				}
			}
			if len(commands) == 0 {
				return nil
			}
			return c.Write.InTx(c, func(u *apiwrite.Unit) error {
				_, err := activity.Start(u, server.Server, commands, activity.Options{})
				return err
			})
		})
	}
}

func (c *Console) onlyProxyUses(server *serverstate.Server, network string) (bool, error) {
	out, err := c.Remote.Run(c, server.Server, []string{"docker network inspect -f json " + quote(network) + " | jq '.[].Containers | if . == {} then null else . end'"}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return false, err
	}
	if out.Null || out.Text == "" || out.Text == "0" {
		return true, nil
	}
	value, _ := apiwrite.Decode([]byte(out.Text))
	containers, _ := value.(*apiwrite.Map)
	if containers == nil || containers.Len() != 1 {
		return false, nil
	}
	container, _ := containers.Get(containers.Keys()[0]).(*apiwrite.Map)
	return container != nil && container.Get("Name") == "coolify-proxy", nil
}

// failDeployments ends the deployments that ran or waited before the restart.
func (c *Console) failDeployments() error {
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		list, err := u.List("application_deployment_queue", "id", "status IN ('in_progress','queued')")
		if err != nil || len(list) == 0 {
			return err
		}
		ids := make([]int64, len(list))
		for i, deployment := range list {
			ids[i] = deployment.ID()
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE application_deployment_queues SET status='failed',finished_at=$2,updated_at=$2 WHERE id=ANY($1)`, ids, c.stamp()); err != nil {
			return err
		}
		c.Line("Marked %d stuck deployments as failed", len(list))
		// A query changes no model, so GitHub gets the status with its own job.
		for _, deployment := range list {
			if err := deployqueue.SyncGithub(u, deployment); err != nil {
				return fmt.Errorf("the GitHub deployment sync: %w", err)
			}
		}
		return nil
	})
}

func (c *Console) setAutoUpdate(enabled bool) error {
	word := map[bool]string{true: "Enabling", false: "Disabling"}[enabled]
	c.Line("%s auto-update", word)
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		settings, err := u.Load("instance_settings", "id=0")
		if err != nil || settings == nil {
			return err
		}
		if err := settings.Set("is_auto_update_enabled", enabled); err != nil {
			return err
		}
		return u.Save(settings)
	})
}

// closeDataDirectories queues one job for each server, so a slow server does not hold up the start.
func closeDataDirectories(c *Console) error {
	servers, err := c.ids(`SELECT id FROM servers WHERE deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return err
	}
	count := 0
	for _, id := range servers {
		server, err := serverstate.Load(c, c.DB, id)
		if err != nil {
			return err
		}
		if server.IsTransferredAway() || server.IsNonRoot() {
			continue
		}
		count++
		if c.Flag("dry-run") {
			var name string
			if err := c.DB.QueryRowContext(c, `SELECT name FROM servers WHERE id=$1`, id).Scan(&name); err != nil {
				return err
			}
			c.Line("%s %s (%s)", server.UUID, name, server.IP)
		} else if err := c.pushFor(`App\Jobs\CloseServerDataDirectoryJob`, id); err != nil {
			return err
		}
	}
	if c.Flag("dry-run") {
		c.Line("Dry run: would queue closing the data directory on %d servers.", count)
	} else {
		c.Line("Queued closing the data directory on %d servers.", count)
	}
	return nil
}
