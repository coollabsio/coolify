package dbstart

import (
	"context"
	"errors"

	"app/internal/activity"
	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/dbstart/certs"
	"app/internal/handoff"
	"app/internal/secretmanager"
	"app/internal/stopping"
)

// Start is StartDatabase::asJob(): it checks the database and queues DatabaseStartJob. reservation is the token of the
// request that queued the action, or nil. A reason not to start goes to a failed activity, because nobody waits for it.
func (d Deps) Start(ctx context.Context, db *Database, reservation *string) error {
	return d.recorded(ctx, db, reservation, "Database start failed.", d.queue)
}

// Restart is RestartDatabase::asJob(). The start script stops the container only after the image pull, so nothing stops
// here.
func (d Deps) Restart(ctx context.Context, db *Database, reservation *string) error {
	return d.recorded(ctx, db, reservation, "Database restart failed.", d.queueRestart)
}

// StartNow is StartDatabase::run() in a request. It returns the ID of the activity, or the reason why nothing starts. The
// service in Deps must act for the user.
func (d Deps) StartNow(ctx context.Context, db *Database) (int64, string, error) {
	return d.now(ctx, db, d.queue)
}

// RestartNow is RestartDatabase::run() in a request. See StartNow.
func (d Deps) RestartNow(ctx context.Context, db *Database) (int64, string, error) {
	return d.now(ctx, db, d.queueRestart)
}

func (d Deps) now(ctx context.Context, db *Database, queue queueFunc) (int64, string, error) {
	reason, err := d.reserveAndQueue(ctx, db, nil, queue)
	if err != nil || reason != "" {
		return 0, reason, err
	}
	id, err := activity.LatestStart(ctx, d.Write, db.UUID())
	return id, "", err
}

// queueFunc queues a start with the token of the reservation. The text is a reason not to start.
type queueFunc func(ctx context.Context, db *Database, token string) (string, error)

func (d Deps) recorded(ctx context.Context, db *Database, reservation *string, message string, queue queueFunc) error {
	before, err := activity.LatestStart(ctx, d.Write, db.UUID())
	if err != nil {
		return err
	}
	reason, failed := d.reserveAndQueue(ctx, db, reservation, queue)
	if failed != nil {
		var known *StartError
		if reason = message; errors.As(failed, &known) {
			reason = known.Message
		}
	}
	if reason == "" || failed == nil && reason == databaseops.InProgress {
		return nil
	}
	ctx = context.WithoutCancel(ctx) // PHP records the failure of a job that ran too long, too.
	latest, err := activity.LatestStart(ctx, d.Write, db.UUID())
	if err != nil || latest != before {
		return errors.Join(failed, err)
	}
	return errors.Join(failed, d.recordFailure(ctx, db, reason))
}

func (d Deps) recordFailure(ctx context.Context, db *Database, reason string) error {
	run, err := d.logStart(ctx, db)
	if err == nil {
		err = run.MarkFailed(ctx, reason)
	}
	return errors.Join(err, d.StatusChanged(ctx, nil))
}

func (d Deps) logStart(ctx context.Context, db *Database) (*activity.StartRun, error) {
	return activity.LogStart(ctx, d.Write, d.Now, db.Model.Class, db.ID(), db.UUID(), db.server.Server.Server)
}

// StatusChanged broadcasts DatabaseStatusChanged to a user. Without a user the event has no channel.
func (d Deps) StatusChanged(ctx context.Context, user *int64) error {
	return d.Push(ctx, `App\Events\DatabaseStatusChanged`, handoff.Args{"userId": user})
}

// reserveAndQueue is StartDatabase::handle(). The text is the message that PHP returns instead of an activity.
func (d Deps) reserveAndQueue(ctx context.Context, db *Database, reservation *string, queue queueFunc) (string, error) {
	uuid, token := db.UUID(), ""
	if reservation == nil {
		acquired, err := databaseops.Acquire(ctx, d.Cache, uuid)
		if err != nil {
			return "", err
		}
		if token = acquired; token == "" {
			return databaseops.InProgress, nil
		}
	} else {
		token = *reservation
		held, err := databaseops.Renew(ctx, d.Cache, uuid, token)
		if err != nil {
			return "", err
		}
		if !held {
			busy, err := d.busy(ctx, uuid, "")
			if err != nil || busy {
				return databaseops.InProgress, err
			}
			return databaseops.Expired, nil
		}
	}
	reason, err := queue(ctx, db, token)
	return reason, errors.Join(err, databaseops.Release(context.WithoutCancel(ctx), d.Cache, uuid, token))
}

func (d Deps) busy(ctx context.Context, uuid, token string) (busy bool, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		busy, err = databaseops.Busy(u, uuid, token)
		return err
	})
	return busy, err
}

func (d Deps) queueRestart(ctx context.Context, db *Database, token string) (string, error) {
	if reason, err := d.refusal(ctx, db, token); err != nil || reason != "" {
		return reason, err
	}
	// Check the remote secrets before the stop: when the secret manager fails, the database keeps running.
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		_, err := (&start{Database: db}).variables(u)
		return err
	})
	var secret *secretmanager.Error
	if errors.As(err, &secret) {
		return secret.Message, nil
	}
	if err != nil {
		return "", err
	}
	if err := (stopping.Deps{Env: d.Env}).ExpectStop(ctx, db.Model.Class, db.ID()); err != nil {
		return "", err
	}
	return d.queue(ctx, db, token)
}

// refusal gives the reason why a database cannot start now.
func (d Deps) refusal(ctx context.Context, db *Database, token string) (reason string, err error) {
	if !d.Functional(db.server.Server) {
		return "Server is not functional", nil
	}
	if busy, err := d.busy(ctx, db.UUID(), token); err != nil || busy {
		return databaseops.InProgress, err
	}
	if apiwrite.Bool(db.Raw("enable_ssl")) {
		if _, err := certs.EnsureCA(ctx, d.Env, db.server.Server.Server); err != nil {
			return "", err
		}
	}
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		reason, err = databaseops.PrerequisiteError(u, db.Record)
		return err
	})
	return reason, err
}

func (d Deps) queue(ctx context.Context, db *Database, token string) (string, error) {
	if reason, err := d.refusal(ctx, db, token); err != nil || reason != "" {
		return reason, err
	}
	var user any
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if p := u.Principal(); p != nil {
			user = p.UserID
		}
		if err := db.Fill(apiwrite.M("restart_count", int64(0), "last_restart_at", nil, "last_restart_type", nil)); err != nil {
			return err
		}
		return u.Save(db.Record)
	}); err != nil {
		return "", err
	}
	run, err := d.logStart(ctx, db)
	if err != nil {
		return "", err
	}
	if err := d.Push(ctx, `App\Jobs\DatabaseStartJob`, handoff.Args{"databaseClass": db.Model.Class, "databaseId": db.ID(), "teamId": db.team, "activityId": run.ID(), "userId": user}); err != nil {
		return "", errors.Join(err, run.MarkFailed(ctx, "Database start could not be queued."))
	}
	if apiwrite.Bool(db.Raw("is_public")) && apiwrite.Int(db.Raw("public_port")) != 0 {
		return "", d.Push(ctx, `App\Actions\Database\StartDatabaseProxy`, handoff.Args{"database": handoff.Model(db.class, db.ID())})
	}
	return "", nil
}
