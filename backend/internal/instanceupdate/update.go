package instanceupdate

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/database"
	"app/internal/handoff"
	"app/internal/jobs/backups"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

var errAlreadyRunning = errors.New("Another Coolify upgrade is already running. Wait for it to finish. " +
	"If it has stopped, you can upgrade again 15 minutes after its last status update.")

// Check is CheckForUpdatesJob::handle(). It logs its errors, because the next check runs in an hour.
func Check(ctx context.Context, d *live.Deps, tries int) error {
	_, err := CheckNow(ctx, d, tries)
	return err
}

// CheckNow is Check for a user who waits for the result: done tells whether the check finished.
func CheckNow(ctx context.Context, d *live.Deps, tries int) (done bool, err error) {
	if config.Get().Local() || d.Instance.Cloud {
		return false, nil
	}
	err = CheckResult(ctx, d)
	var v Versions
	var ok bool
	if err == nil {
		v, ok, err = refresh(ctx, d, tries)
	}
	if err == nil && ok {
		err = d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\CheckTraefikVersionJob`})
	}
	if err == nil && ok {
		err = change(ctx, d, func(settings *models.InstanceSettings) *apiwrite.Map {
			return apiwrite.M("new_version_available", settings.UpdateChannel != "custom" && phpvalue.CompareVersions(v.Coolify, d.Instance.Version) > 0)
		})
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	logged(err, "cannot check for Coolify updates")
	return err == nil && ok, nil
}

// Run is UpdateCoolifyJob::handle(): it checks for a new version and starts the upgrade script.
func Run(ctx context.Context, d *live.Deps) error {
	if err := Check(ctx, d, 3); err != nil {
		return err
	}
	settings, err := notify.Settings(ctx, d)
	if err != nil {
		return err
	}
	if !settings.NewVersionAvailable {
		return nil
	}
	err = update(ctx, d, settings)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errAlreadyRunning) {
		log.Print("instanceupdate: another upgrade runs, so the automatic update was skipped")
		return nil // That upgrade keeps its saved attempt, so its result is still reported.
	}
	if err == nil {
		return nil
	}
	log.Print("instanceupdate: the automatic update failed")
	logged(writeError(ctx, d, err.Error()), "cannot write the upgrade status")
	return failed(ctx, d, err.Error())
}

// update is UpdateCoolify::handle() of an automatic update.
func update(ctx context.Context, d *live.Deps, settings *models.InstanceSettings) error {
	server, err := host(ctx, d)
	if err != nil {
		return err
	}
	if server == nil {
		return errors.New(`No query results for model [App\Models\Server] 0`)
	}
	if config.Get().Local() {
		if err := backups.BeforeUpdate(ctx, d); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
		return ctx.Err()
	}
	if settings.UpdateChannel == "custom" {
		return nil
	}
	running := d.Instance.Version
	latest, err := newest(ctx, d, 3)
	if err != nil {
		return err
	}
	if !settings.IsAutoUpdateEnabled || phpvalue.CompareVersions(latest.Coolify, running) <= 0 {
		return nil
	}

	if err := backups.BeforeUpdate(ctx, d); err != nil {
		return err
	}
	// The lock is checked before the attempt is saved, so a running upgrade keeps its own saved attempt.
	status, err := readStatus(ctx, d, server)
	if err != nil {
		return err
	}
	if isRunning(status, d.Now()) {
		return errAlreadyRunning
	}
	err = change(ctx, d, func(*models.InstanceSettings) *apiwrite.Map {
		return apiwrite.M("auto_update_target_version", latest.Coolify, "auto_update_started_at", d.Now().UTC().Format(time.DateTime))
	})
	if err != nil {
		return err
	}
	if err := startScript(ctx, d, server, latest, ""); err != nil {
		return err
	}
	notifyRoot(ctx, d, "Automatic update started: Coolify "+running+" to "+latest.Coolify+".", true)
	return change(ctx, d, func(*models.InstanceSettings) *apiwrite.Map { return apiwrite.M("new_version_available", false) })
}

// newest is the version of the CDN, or the stored one when the CDN does not answer.
func newest(ctx context.Context, d *live.Deps, tries int) (Versions, error) {
	running := d.Instance.Version
	channels, latest, err := fetch(ctx, d, tries)
	if err != nil || channels == nil {
		if latest, err = Load(ctx, d); err != nil {
			latest = Versions{Coolify: "0.0.0"}
		}
		if phpvalue.CompareVersions(latest.Coolify, running) < 0 {
			return latest, errors.New("Cannot determine latest version: CDN unavailable and cache version (" + latest.Coolify + ") is older than running version (" + running + ")")
		}
		log.Print("instanceupdate: the CDN has no versions.json, so the stored version is used")
	}
	return latest, nil
}

// startScript is UpdateCoolify::update(). An empty registry is the one of the instance settings.
func startScript(ctx context.Context, d *live.Deps, server *remote.Server, target Versions, registry string) error {
	settings, err := notify.Settings(ctx, d)
	if err != nil {
		return err
	}
	helper, err := helperVersion(d, settings)
	if err != nil {
		return err
	}
	if registry == "" {
		registry = settings.DockerRegistryURL
	}
	if registry == "" || registry == "0" {
		registry = "docker.io"
	}
	script := target.Script
	if script == "" {
		script = defaultScriptURL()
	}
	if database.IsSQLite(config.Get().Database.URL) {
		// An older script starts PostgreSQL and an image that cannot open the SQLite file. It must not replace the script on the host.
		out, err := d.Remote.Run(ctx, server, []string{"curl -fsSL " + script + " | grep -c docker-compose.sqlite.yml"}, remote.Opts{IgnoreErrors: true})
		if err != nil {
			return err
		}
		if count := phpvalue.Trim(out.Text); count == "" || count == "0" {
			return errors.New("The upgrade script of Coolify " + target.Coolify + " does not support SQLite or cannot be downloaded, so the update was not started.")
		}
	}
	// The download runs before the activity, so its error reaches the update dialog.
	if _, err := d.Remote.Run(ctx, server, []string{"curl -fsSL " + script + " -o /data/coolify/source/upgrade.sh"}, remote.Opts{}); err != nil {
		return fmt.Errorf("The upgrade script of Coolify %s could not be downloaded, so the update was not started. Error: %w", target.Coolify, err)
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := activity.Start(u, server, []string{
			"bash /data/coolify/source/upgrade.sh " + remote.Quote(target.Coolify) + " " + remote.Quote(helper) + " " + remote.Quote(registry),
		}, activity.Options{})
		return err
	})
}

// ClearError removes the error of the last attempt. It runs before the answer of the request, because the dialog asks for
// the status right after it.
func ClearError(ctx context.Context, d *live.Deps) {
	logged(clearError(ctx, d), "cannot remove the error of the last update")
}

// Start is the update that an admin starts, after the answer of the request. A failure goes to the status file, which the
// dialog reads.
func Start(ctx context.Context, d *live.Deps) {
	if err := manual(ctx, d); err != nil {
		logged(err, "cannot start the update")
		logged(writeError(ctx, d, err.Error()), "cannot write the upgrade status")
	}
}

// workerTakesJobs refuses an update while every worker is paused. The upgrade script runs in a queue job, which would
// wait and start the update at an unexpected time. An automatic update is a job itself, so a worker takes jobs then.
func workerTakesJobs(ctx context.Context, d *live.Deps) error {
	nodes, err := live.Nodes(ctx, d.Queue)
	if err != nil {
		return err
	}
	if len(nodes) > 0 && !slices.ContainsFunc(nodes, func(n live.Node) bool { return n.State != live.StatePaused }) {
		return errors.New("The worker is paused. Resume it, then start the update again.")
	}
	return nil
}

// manual is UpdateCoolify::handle(manual_update: true).
func manual(ctx context.Context, d *live.Deps) error {
	if config.Get().Local() {
		return backups.BeforeUpdate(ctx, d)
	}
	settings, err := notify.Settings(ctx, d)
	if err != nil {
		return err
	}
	server, err := host(ctx, d)
	if err != nil || server == nil {
		return err
	}
	custom, target, registry := settings.UpdateChannel == "custom", Versions{}, ""
	if custom {
		target.Coolify, registry = phpvalue.OrEmpty(settings.UpdateCustomTag), "ghcr.io"
		if target.Coolify == "" {
			return nil
		}
	} else if target, err = newest(ctx, d, 1); err != nil {
		return err
	} else if phpvalue.CompareVersions(target.Coolify, d.Instance.Version) < 0 {
		return errors.New("Cannot downgrade from " + d.Instance.Version + " to " + target.Coolify + ". If you need to downgrade, please do so manually via Docker commands.")
	}
	if err := workerTakesJobs(ctx, d); err != nil {
		return err
	}
	if err := backups.BeforeUpdate(ctx, d); err != nil {
		return err
	}
	status, err := readStatus(ctx, d, server)
	if err != nil {
		return err
	}
	if isRunning(status, d.Now()) {
		return errAlreadyRunning
	}
	if err := startScript(ctx, d, server, target, registry); err != nil || custom {
		return err
	}
	return change(ctx, d, func(*models.InstanceSettings) *apiwrite.Map { return apiwrite.M("new_version_available", false) })
}
