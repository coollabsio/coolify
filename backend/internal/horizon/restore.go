package horizon

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpserialize"
	"app/internal/sqltext"
)

// unavailable is an error of the database, after which the job can be read later.
type unavailable struct{ error }

// restore adds the arguments that a class does not store. PHP needs them only in the constructor, and Go when it runs.
func (r *reader) restore(class string, v *phpserialize.Value, args handoff.Args) error {
	text := func(name string) string {
		value, _ := v.Property(name).Str()
		return value
	}
	switch strings.TrimPrefix(class, `App\`) {
	case `Notifications\Application\DeploymentFailed`, `Notifications\Application\DeploymentSuccess`:
		if text("commit_sha") == "" && text("commit_message") == "" {
			return nil // PHP created it without the deployment.
		}
		return r.find(args, "deployment", "ApplicationDeploymentQueue", `SELECT id FROM application_deployment_queues WHERE deployment_uuid=$1`, text("deployment_uuid"))
	case `Notifications\Application\PreviewApprovalRequired`:
		url := text("deployment_url")
		args["deployment_uuid"], args["commit"] = url[strings.LastIndexByte(url, '/')+1:], text("commit")
	case `Notifications\Database\BackupSuccess`:
		database, ok := args["database"].(handoff.ModelRef)
		if !ok {
			return errors.New("the notification has no database")
		}
		return r.find(args, "backup", "ScheduledDatabaseBackup", `SELECT id FROM scheduled_database_backups WHERE database_type=$1 AND database_id=$2 ORDER BY frequency=$3 DESC, id LIMIT 1`,
			`App\Models\`+database.Model, database.ID, text("frequency"))
	case `Notifications\ApiTokenFailingNotification`:
		return r.find(args, "token", "PersonalAccessToken", `SELECT id FROM personal_access_tokens WHERE name=$1 ORDER BY id DESC LIMIT 1`, text("tokenName"))
	case `Notifications\ImageScan\ExploitedProblemFound`:
		// It keeps only texts, so that a deleted resource does not stop it.
		stored := apiwrite.M()
		for _, item := range v.Properties() {
			value, err := plain(item.Value)
			if err != nil {
				return err
			}
			stored.Set(item.Key.String(), value)
		}
		args["stored"] = stored
	case `Events\SentinelSynchronized`, `Events\SentinelRestarted`, `Events\TransferFinishChanged`:
		return r.find(args, "server", "Server", `SELECT id FROM servers WHERE uuid=$1`, text("serverUuid"))
	}
	return nil
}

func (r *reader) find(args handoff.Args, name, model string, query sqltext.SQL, values ...any) error {
	var id int64
	err := r.db.QueryRowContext(r.ctx, query, values...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("the %s of the job is gone", name)
	}
	if err != nil {
		return unavailable{err}
	}
	args[name] = handoff.Model(model, id)
	return nil
}

// volumes translates a step of the chain that copies the volumes of a resource, with the steps that wait behind it.
func (r *reader) volumes(v *phpserialize.Value) (job handoff.Job, found bool, err error) {
	waiting := v.Property("chained").Items()
	recovery := v.Property("chainCatchCallbacks").Items()
	if v.Class() != `Illuminate\Queue\CallQueuedClosure` && len(waiting) == 0 && len(recovery) == 0 {
		return job, false, nil
	}
	steps := []*phpserialize.Value{v}
	for _, item := range waiting {
		text, _ := item.Value.Str()
		step, err := phpserialize.ParseInert(text)
		if err != nil {
			return job, true, err
		}
		steps = append(steps, step)
	}
	args, volumes, stops, running := handoff.Args{}, []any{}, false, false
	// The start step and the recovery callback both capture the approved build settings.
	restoreSource := func(used *phpserialize.Value) error {
		var err error
		if args["resource"], err = plain(used.Get("source")); err != nil {
			return err
		}
		if configuration := used.Get("configuration"); configuration != nil {
			args["configuration"], err = plain(configuration)
		}
		return err
	}
	for _, step := range steps {
		switch class := step.Class(); class {
		case `Illuminate\Queue\CallQueuedClosure`:
			code, used, err := closure(step.Property("closure"))
			if err != nil {
				return job, true, err
			}
			if err := restoreSource(used); err != nil {
				return job, true, err
			}
			switch {
			case strings.Contains(code, "stopSource"):
				stops, running = true, true
			case strings.Contains(code, "startSource"):
				running = true
			default:
				return job, true, errors.New("unknown closure in a chain")
			}
		case `App\Jobs\FinalizeResourceMigrationJob`:
			move, err := r.object(step)
			if err != nil {
				return job, true, err
			}
			args["resource"], args["destination"] = move.Args["resource"], move.Args["destination"]
		case `App\Jobs\VolumeCloneJob`, `App\Jobs\HostPathCloneJob`:
			clone, err := r.object(step)
			if err != nil {
				return job, true, err
			}
			a := clone.Args
			volume := map[string]any{"source": a["sourcePath"], "target": a["targetPath"], "volume": nil}
			if persistent, ok := a["persistentVolume"].(handoff.ModelRef); ok {
				volume = map[string]any{"source": a["sourceVolume"], "target": a["targetVolume"], "volume": persistent.ID}
			}
			volumes = append(volumes, volume)
			args["sourceServer"], args["targetServer"] = a["sourceServer"], a["targetServer"]
			if args["targetServer"] == nil {
				args["targetServer"] = a["sourceServer"]
			}
		default:
			return job, true, fmt.Errorf("unknown class %s in a chain", class)
		}
	}
	if len(recovery) > 0 {
		code, used, err := closure(recovery[0].Value)
		if err != nil || !strings.Contains(code, "recoverSource") {
			return job, true, errors.Join(errors.New("unknown closure behind a chain"), err)
		}
		if err := restoreSource(used); err != nil {
			return job, true, err
		}
		running = used.Get("wasRunning").Truthy()
	}
	args["volumes"] = volumes
	if args["destination"] == nil {
		args["stops"], args["starts"] = stops, running
	}
	return handoff.Job{Class: handoff.VolumeTransfer, Args: args}, true, nil
}

// closure returns the source text and the variables of a SerializableClosure. Go never runs the text.
func closure(v *phpserialize.Value) (code string, used *phpserialize.Value, err error) {
	for range 3 { // SerializableClosure, then its signed form, then the text of the closure itself.
		inner := v.Property("serializable")
		if inner == nil {
			break
		}
		if text, isText := inner.Str(); isText {
			if inner, err = phpserialize.ParseInert(text); err != nil {
				return "", nil, err
			}
		}
		v = inner
	}
	code, isText := v.Property("function").Str()
	if !isText {
		return "", nil, errors.New("a closure cannot be read")
	}
	return code, v.Property("use"), nil
}
