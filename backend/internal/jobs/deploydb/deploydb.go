// Package deploydb runs the queued start and stop of standalone databases and of their public port proxies.
package deploydb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/dbstart"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"github.com/redis/go-redis/v9"
)

func init() {
	live.Register("DatabaseStartJob", databaseStart, live.Options{Tries: 1, Timeout: 600 * time.Second, Failed: databaseStartFailed})
	live.RegisterAction(`Database\StartDatabase`, startDatabase)
	live.RegisterAction(`Database\RestartDatabase`, restartDatabase)
	live.RegisterAction(`Database\StopDatabase`, stopDatabase)
	live.RegisterAction(`Database\StartDatabaseProxy`, startDatabaseProxy)
	live.RegisterAction(`Database\StopDatabaseProxy`, stopDatabaseProxy)
}

func envOf(d *live.Deps) *serverstate.Env {
	locks, _ := d.Queue.Redis.(*redis.Client)
	return &serverstate.Env{
		DB: d.DB, Cache: remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix},
		Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud,
	}
}

func starts(d *live.Deps) dbstart.Deps { return dbstart.Deps{Env: envOf(d)} }

type startArgs struct {
	DatabaseClass                  string
	DatabaseID, TeamID, ActivityID int64
	UserID                         *int64
}

func databaseStart(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args startArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	db, err := dbstart.Load(ctx, starts(d), strings.TrimPrefix(args.DatabaseClass, `App\Models\`), args.DatabaseID)
	if err != nil {
		return err
	}
	return inPHP(starts(d).RunQueued(ctx, dbstart.Request{Database: db, Team: args.TeamID, Activity: args.ActivityID, User: args.UserID}))
}

func databaseStartFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var args startArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return starts(d).Failed(ctx, args.ActivityID, args.UserID, cause)
}

func inPHP(err error) error {
	if errors.Is(err, dbstart.ErrRunInPHP) {
		return live.ErrRunInPHP
	}
	return err
}

// load reads the database of an action, also one in the trash.
func load(ctx context.Context, d *live.Deps, ref handoff.ModelRef) (*dbstart.Database, error) {
	db, err := dbstart.LoadWithTrashed(ctx, starts(d), ref.Model, ref.ID)
	if errors.Is(err, dbstart.ErrMissing) {
		return nil, live.ErrMissingModel
	}
	return db, err
}

func startDatabase(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	return reserved(ctx, d, raw, dbstart.Deps.Start)
}

func restartDatabase(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	return reserved(ctx, d, raw, dbstart.Deps.Restart)
}

func reserved(ctx context.Context, d *live.Deps, raw json.RawMessage, run func(dbstart.Deps, context.Context, *dbstart.Database, *string) error) error {
	var args struct {
		Database    handoff.ModelRef
		Reservation *string
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	db, err := load(ctx, d, args.Database)
	if err != nil {
		return err
	}
	return run(starts(d), ctx, db, args.Reservation)
}

func stopDatabase(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	_, err := Stop(ctx, d, raw) // The action returns the message of a failed stop, so the job succeeds.
	return err
}

// Stop is StopDatabase::run() with the arguments by name. It returns the message of a failed stop.
func Stop(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
	args := struct {
		Database                                                                   handoff.ModelRef
		DockerCleanup, ResetRestartCount, RemoveContainer, KeepAnonymousDataVolume bool
	}{DockerCleanup: true, ResetRestartCount: true, RemoveContainer: true, KeepAnonymousDataVolume: true}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", err
	}
	database, err := stopping.LoadResource(ctx, d.DB, args.Database.Model, args.Database.ID, nil)
	if err != nil {
		return "", err
	}
	if database == nil {
		return "", live.ErrMissingModel
	}
	if args.RemoveContainer && args.KeepAnonymousDataVolume && args.Database.Model == "StandaloneClickhouse" {
		// A removed container loses the link to the unnamed volume that holds the data.
		unnamed, err := unnamedVolume(ctx, d, args.Database.ID)
		if err != nil {
			return "", err
		}
		args.RemoveContainer = !unnamed
	}
	return stopping.Deps{Env: envOf(d)}.Database(ctx, database, stopping.DatabaseOptions{
		DockerCleanup: args.DockerCleanup, KeepRestartCount: !args.ResetRestartCount, KeepContainer: !args.RemoveContainer,
	})
}

func unnamedVolume(ctx context.Context, d *live.Deps, id int64) (found bool, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.List("standalone_clickhouse", "id", "id=$1", id)
		if err != nil || len(rows) == 0 {
			return err
		}
		name, err := databaseops.AnonymousDataVolume(u, rows[0])
		found = name != ""
		return err
	})
	return found, err
}

func startDatabaseProxy(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Database handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	var public *dbstart.Public
	if args.Database.Model == "ServiceDatabase" {
		var err error
		if public, err = dbstart.LoadServiceDatabase(ctx, starts(d), args.Database.ID); errors.Is(err, dbstart.ErrMissing) {
			return live.ErrMissingModel
		} else if err != nil {
			return err
		}
	} else {
		db, err := load(ctx, d, args.Database)
		if err != nil {
			return err
		}
		public = db.Public()
	}
	return inPHP(starts(d).StartProxy(ctx, public))
}

func stopDatabaseProxy(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Database handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	stops := stopping.Deps{Env: envOf(d)}
	if args.Database.Model != "ServiceDatabase" {
		database, err := stopping.LoadResource(ctx, d.DB, args.Database.Model, args.Database.ID, nil)
		if err != nil {
			return err
		}
		if database == nil {
			return live.ErrMissingModel
		}
		if database.Server == nil {
			return stopping.ErrNoServer
		}
		return stops.DatabaseProxy(ctx, database.UUID, database.Server)
	}
	var uuid string
	var serverID int64
	if err := d.DB.QueryRowContext(ctx, "SELECT p.uuid, coalesce(s.server_id, -1) FROM service_databases p LEFT JOIN services s ON s.id=p.service_id AND s.deleted_at IS NULL WHERE p.id=$1", args.Database.ID).
		Scan(&uuid, &serverID); errors.Is(err, sql.ErrNoRows) {
		return live.ErrMissingModel
	} else if err != nil {
		return err
	}
	server, err := stopping.LoadServer(ctx, d.DB, serverID, false)
	if err != nil {
		return err
	}
	if server == nil {
		return stopping.ErrNoServer
	}
	return stops.DatabaseProxy(ctx, uuid, server)
}
