package instanceupdate

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/jobs/backups"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/remote"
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
	if os.Getenv("APP_ENV") == "local" || d.Instance.Cloud {
		return false, nil
	}
	err = checkResult(ctx, d)
	var v Versions
	var ok bool
	if err == nil {
		v, ok, err = refresh(ctx, d, tries)
	}
	if err == nil && ok {
		err = d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\CheckTraefikVersionJob`})
	}
	if err == nil && ok {
		err = change(ctx, d, func(settings *apiwrite.Record) *apiwrite.Map {
			return apiwrite.M("new_version_available", settings.Text("update_channel") != "custom" && phpvalue.CompareVersions(v.Coolify, d.Instance.Version) > 0)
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
	settings, err := notify.InstanceSettings(ctx, d)
	if err != nil {
		return err
	}
	if !apiwrite.Bool(settings.Get("new_version_available")) {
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
func update(ctx context.Context, d *live.Deps, settings *apiwrite.Record) error {
	server, err := host(ctx, d)
	if err != nil {
		return err
	}
	if server == nil {
		return errors.New(`No query results for model [App\Models\Server] 0`)
	}
	if os.Getenv("APP_ENV") == "local" {
		if err := backups.BeforeUpdate(ctx, d); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
		}
		return ctx.Err()
	}
	if settings.Text("update_channel") == "custom" {
		return nil
	}
	running := d.Instance.Version
	channels, latest, err := fetch(ctx, d, 3)
	if err != nil || channels == nil {
		if latest, err = Load(ctx, d); err != nil {
			latest = Versions{Coolify: "0.0.0"}
		}
		if phpvalue.CompareVersions(latest.Coolify, running) < 0 {
			return errors.New("Cannot determine latest version: CDN unavailable and cache version (" + latest.Coolify + ") is older than running version (" + running + ")")
		}
		log.Print("instanceupdate: the CDN has no versions.json, so the stored version is used")
	}
	if !apiwrite.Bool(settings.Get("is_auto_update_enabled")) || phpvalue.CompareVersions(latest.Coolify, running) <= 0 {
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
	err = change(ctx, d, func(*apiwrite.Record) *apiwrite.Map {
		return apiwrite.M("auto_update_target_version", latest.Coolify, "auto_update_started_at", d.Now().UTC().Format(time.DateTime))
	})
	if err != nil {
		return err
	}
	if settings, err = notify.InstanceSettings(ctx, d); err != nil {
		return err
	}
	helper, err := helperVersion(d, settings)
	if err != nil {
		return err
	}
	registry := settings.Text("docker_registry_url")
	if registry == "" || registry == "0" {
		registry = "docker.io"
	}
	script := latest.Script
	if script == "" {
		script = defaultScriptURL()
	}
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := activity.Start(u, server, []string{
			"curl -fsSL " + script + " -o /data/coolify/source/upgrade.sh",
			"bash /data/coolify/source/upgrade.sh " + remote.Quote(latest.Coolify) + " " + remote.Quote(helper) + " " + remote.Quote(registry),
		}, activity.Options{})
		return err
	})
	if err != nil {
		return err
	}
	notifyRoot(ctx, d, "Automatic update started: Coolify "+running+" to "+latest.Coolify+".", true)
	return change(ctx, d, func(*apiwrite.Record) *apiwrite.Map { return apiwrite.M("new_version_available", false) })
}
