package instanceupdate

import (
	"context"
	"log"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/models"
)

const (
	logHint = " Log: /data/coolify/source/upgrade-*.log"
	// An attempt without the target version after this long failed.
	resultTimeout = 30 * time.Minute
)

// notifyRoot is AutoUpdateNotifier::notify(). It is false when the notification could not be queued.
func notifyRoot(ctx context.Context, d *live.Deps, message string, success bool) bool {
	found, err := models.Exists[models.Team](d.Write.Context(ctx), "id=0")
	if err == nil && found {
		err = d.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
			"notifiable": handoff.Model("Team", 0), "message": message, "success": success}})
	}
	if err != nil {
		log.Print("instanceupdate: cannot queue the notification about the automatic update")
	}
	return err == nil
}

func notifyFailure(ctx context.Context, d *live.Deps, reason string) bool {
	settings, err := notify.Settings(ctx, d)
	if err != nil {
		return false
	}
	return notifyRoot(ctx, d, "Automatic update failed: "+reason+"\n\nFix the cause, then start the update again: "+notify.BaseURL(settings)+"/settings/updates", false)
}

// failed is AutoUpdateNotifier::failed().
func failed(ctx context.Context, d *live.Deps, reason string) error {
	err := change(ctx, d, func(*models.InstanceSettings) *apiwrite.Map {
		return apiwrite.M("auto_update_target_version", nil, "auto_update_started_at", nil)
	})
	if err != nil {
		return err
	}
	notifyFailure(ctx, d, reason)
	return nil
}

// CheckResult is AutoUpdateNotifier::CheckResult(): it reports the result of the saved attempt one time.
func CheckResult(ctx context.Context, d *live.Deps) error {
	settings, err := notify.Settings(ctx, d)
	if err != nil {
		return err
	}
	target := phpvalue.OrEmpty(settings.AutoUpdateTargetVersion)
	if strings.TrimSpace(target) == "" {
		return nil
	}
	var started time.Time
	hasStarted := settings.AutoUpdateStartedAt != nil
	if hasStarted {
		started = *settings.AutoUpdateStartedAt
	}
	report := func(send func() bool) error {
		if claimed, err := claim(ctx, d, target); err != nil || !claimed || send() {
			return err
		}
		return restore(ctx, d, target, settings.AutoUpdateStartedAt)
	}
	running := d.Instance.Version
	if hasReached(running, target) {
		return report(func() bool {
			return notifyRoot(ctx, d, "Automatic update finished: Coolify is now on "+running+".", true)
		})
	}
	status := ""
	if server, err := host(ctx, d); err != nil {
		log.Print("instanceupdate: cannot read the upgrade status")
	} else if server != nil {
		if status, err = readStatus(ctx, d, server); err != nil {
			log.Print("instanceupdate: cannot read the upgrade status")
		}
	}
	parts := append(strings.Split(strings.TrimSpace(status), "|"), "", "")
	if parts[0] == "error" && writtenDuring(parts[2], started, hasStarted, d.Now()) {
		return report(func() bool {
			return notifyFailure(ctx, d, "the upgrade to "+target+" stopped with this error: "+parts[1]+"."+logHint)
		})
	}
	if (!hasStarted || started.Before(d.Now().Add(-resultTimeout))) && !isRunning(status, d.Now()) {
		return report(func() bool {
			return notifyFailure(ctx, d, "Coolify "+target+" did not start within 30 minutes. Coolify "+running+" is still running."+logHint)
		})
	}
	return nil
}

// writtenDuring tells whether an error in the status file belongs to the attempt. An older one stays there until the
// new upgrade script writes its first step.
func writtenDuring(written string, started time.Time, hasStarted bool, now time.Time) bool {
	if !hasStarted {
		return true
	}
	at := now // Carbon reads an empty text as the current time.
	if strings.TrimSpace(written) != "" {
		var ok bool
		if at, ok = parseTime(written); !ok {
			return false
		}
	}
	return !at.Before(started.Truncate(time.Second))
}

// claim clears the attempt. It is false when another run already reported it.
func claim(ctx context.Context, d *live.Deps, target string) (bool, error) {
	result, err := d.DB.ExecContext(ctx, `UPDATE instance_settings SET auto_update_target_version = NULL, auto_update_started_at = NULL, updated_at = $2
		WHERE id = 0 AND auto_update_target_version = $1`, target, d.Now().UTC().Format(time.DateTime))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// restore saves a claimed attempt again, so that the next check reports it.
func restore(ctx context.Context, d *live.Deps, target string, started *time.Time) error {
	_, err := d.DB.ExecContext(context.WithoutCancel(ctx), `UPDATE instance_settings SET auto_update_target_version = $1, auto_update_started_at = $2, updated_at = $3
		WHERE id = 0 AND auto_update_target_version IS NULL`, target, started, d.Now().UTC().Format(time.DateTime))
	return err
}
