package dbstart

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/secretmanager"
	"app/internal/servicefiles"
)

const (
	startLock  = 900 * time.Second // ResourceStartActivity::DATABASE_START_LOCK_SECONDS
	superseded = "Skipped: a newer start of this database was requested."
	starting   = "Skipped: another start of this database is still running."
)

// Request is DatabaseStartJob.
type Request struct {
	Database *Database
	Team     int64
	Activity int64
	User     *int64
}

// RunQueued is DatabaseStartJob::handle().
func (d Deps) RunQueued(ctx context.Context, r Request) error {
	if r.Database.team != r.Team {
		return errors.New("the database belongs to another team")
	}
	uuid := r.Database.UUID()
	run, err := activity.FindStart(ctx, d.Write, d.Now, r.Activity)
	if err != nil {
		return err
	}
	if run.Status() != activity.Queued {
		return d.StatusChanged(ctx, r.User)
	}
	newer, err := run.NewerStart(ctx, uuid)
	if err != nil {
		return err
	}
	if newer {
		return errors.Join(run.MarkFailed(ctx, superseded), d.StatusChanged(ctx, r.User))
	}
	release, held, err := d.Cache.Lock(ctx, "database-start:"+uuid, startLock)
	if err != nil {
		return err
	}
	if !held {
		return errors.Join(run.MarkFailed(ctx, starting), d.StatusChanged(ctx, r.User))
	}
	defer release()
	if err := d.Run(ctx, r.Database, run); err != nil {
		return err
	}
	// The container runs this configuration now, so "configuration changed" compares with it.
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := servicefiles.DatabaseChanged(u, r.Database.Record, true)
		return err
	}); err != nil {
		return err
	}
	if err := d.Refresh(ctx, r.Database); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("could not refresh the status of the started database %s", uuid)
	}
	if err := d.markStarted(ctx, r.Database); err != nil {
		return err
	}
	return d.StatusChanged(ctx, r.User)
}

// markStarted stores when the database ran for the first time.
func (d Deps) markStarted(ctx context.Context, db *Database) error {
	if db.Raw("started_at") != nil || !strings.Contains(db.Text("status"), "running") {
		return nil
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := db.Set("started_at", u.Now().Format(time.DateTime)); err != nil {
			return err
		}
		return u.Save(db.Record)
	})
}

// Failed is DatabaseStartJob::failed().
func (d Deps) Failed(ctx context.Context, id int64, user *int64, cause error) error {
	run, err := activity.FindStart(ctx, d.Write, d.Now, id)
	if err == nil {
		message := "Database start failed."
		var known *StartError
		if errors.As(cause, &known) {
			message = known.Message
		}
		var secret *secretmanager.Error
		if errors.As(cause, &secret) {
			message = secret.Message
		}
		err = run.MarkFailed(ctx, message)
	} else if errors.Is(err, activity.ErrMissing) {
		err = nil
	}
	return errors.Join(err, d.StatusChanged(ctx, user))
}
