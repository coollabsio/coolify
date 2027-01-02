package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cloneresource"
	"app/internal/databaseops"
	"app/internal/dbstart"
	"app/internal/deployqueue"
	"app/internal/handoff"
	"app/internal/jobs/deploydb"
	"app/internal/jobs/deploysvc"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/resourcestatus"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/models"
)

func init() {
	live.RegisterQueue("GoVolumeTransfer", transferVolumes, live.Options{Limits: transferLimits, Failed: transferFailed})
}

// volumeTransfer copies the volumes of a resource. PHP does it in a chain: one job for each volume, then the last step. Go
// does all steps in one job.
type volumeTransfer struct {
	Resource                   handoff.ModelRef
	SourceServer, TargetServer handoff.ModelRef
	Volumes                    []struct {
		Source, Target string
		Volume         *int64 // Nil for a host path.
	}
	// Destination is where the resource moves after the copy. Without one, the copy belongs to a clone. Then the source
	// stops before the copy and starts after it.
	Destination   *handoff.ModelRef
	Configuration *json.RawMessage
	// Only for a chain that started in PHP: the steps that are left. Nil means that the status of the source decides.
	Stops, Starts *bool
}

// transferLimits gives each volume the hour that it has in PHP.
func transferLimits(_ context.Context, _ *live.Deps, raw json.RawMessage) (time.Duration, time.Duration, error) {
	var t volumeTransfer
	err := json.Unmarshal(raw, &t)
	return time.Duration(len(t.Volumes)+1) * time.Hour, 0, err
}

func transferVolumes(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var t volumeTransfer
	if err := json.Unmarshal(raw, &t); err != nil {
		return err
	}
	if t.Destination != nil {
		if err := t.copy(ctx, d); err != nil {
			return err
		}
		return finalize(ctx, d, t.Resource, *t.Destination)
	}
	s, err := t.loadSource(ctx, d)
	if err != nil {
		return err
	}
	if t.Starts == nil {
		running, err := s.isRunning(ctx)
		if err != nil {
			return err
		}
		t.Stops, t.Starts = &running, &running
	}
	err = func() error {
		if t.Stops != nil && *t.Stops {
			if err := s.checkImage(ctx); err != nil {
				return err
			}
			if err := s.stop(ctx); err != nil {
				return err
			}
		}
		if err := t.copy(ctx, d); err != nil {
			return err
		}
		if *t.Starts {
			if reason := s.start(ctx); reason != "" {
				return &stepError{message: reason, step: startFailed}
			}
		}
		return nil
	}()
	if err == nil || ctx.Err() != nil {
		return err // transferFailed starts the source again when the worker stops or the time is over.
	}
	return recovered{errors.Join(err, s.recover(ctx, *t.Starts, err))}
}

// recovered is a failure after which the source runs again and the team knows the reason.
type recovered struct{ error }

func (e recovered) Unwrap() error { return e.error }

// transferFailed is for a job that ended before it could start the source again, for example because the worker crashed.
func transferFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var t volumeTransfer
	if err := json.Unmarshal(raw, &t); err != nil || t.Destination != nil || errors.As(cause, new(recovered)) || errors.Is(cause, live.ErrMissingModel) {
		return err
	}
	// Shorter than the time of the hook, so that the failure can still be reported.
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	s, err := t.loadSource(ctx, d)
	if err != nil {
		return err
	}
	// The status can already say that the source is stopped, also when the transfer did it.
	ran := t.Starts == nil || *t.Starts
	return s.recover(ctx, ran, cause)
}

func (t *volumeTransfer) copy(ctx context.Context, d *live.Deps) error {
	for _, volume := range t.Volumes {
		args, run := map[string]any{"sourceServer": t.SourceServer, "targetServer": t.TargetServer}, cloneHostPath
		if volume.Volume == nil {
			args["sourcePath"], args["targetPath"] = volume.Source, volume.Target
		} else {
			run = cloneVolume
			args["sourceVolume"], args["targetVolume"], args["persistentVolume"] = volume.Source, volume.Target, handoff.Model("LocalPersistentVolume", *volume.Volume)
		}
		raw, err := json.Marshal(args)
		if err != nil {
			return err
		}
		step, cancel := context.WithTimeout(ctx, time.Hour)
		err = run(step, d, raw)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

type step int

const (
	stopFailed    step = iota + 1 // Nothing was copied.
	partlyStopped                 // Nothing was copied, and some containers of an application are gone.
	startFailed                   // The data was copied.
)

type stepError struct {
	message string
	step    step
}

func (e *stepError) Error() string { return e.message }

// source is the resource whose volumes a clone copies.
type source struct {
	*live.Deps
	ref           handoff.ModelRef
	resource      *stopping.Resource
	configuration *apiwrite.Map
}

func (t *volumeTransfer) loadSource(ctx context.Context, d *live.Deps) (*source, error) {
	ref := t.Resource
	var configuration *apiwrite.Map
	if t.Configuration != nil {
		value, err := apiwrite.Decode(*t.Configuration)
		if err != nil {
			return nil, err
		}
		// PHP encodes the marker for a limited member as an empty list. A missing marker means no restriction.
		if list, ok := value.([]any); ok && len(list) == 0 {
			configuration = apiwrite.M()
		} else if snapshot, ok := value.(*apiwrite.Map); ok {
			configuration = snapshot
		} else {
			return nil, errors.New("invalid clone build configuration")
		}
	}
	resource, err := stopping.LoadResource(ctx, d.DB, ref.Model, ref.ID, nil)
	if err == nil && resource == nil {
		err = live.ErrMissingModel
	}
	return &source{d, ref, resource, configuration}, err
}

func (s *source) isApplication() bool { return s.ref.Model == "Application" }
func (s *source) isService() bool     { return s.ref.Model == "Service" }

// isRunning reads the status that Coolify stores.
func (s *source) isRunning(ctx context.Context) (bool, error) {
	if !s.isService() {
		var status string
		if err := s.DB.QueryRowContext(ctx, "SELECT coalesce(status,'') FROM "+sqltext.Name(s.resource.Table)+" WHERE id=$1", s.ref.ID).Scan(&status); err != nil {
			return false, err
		}
		var others []string
		if s.isApplication() {
			var err error
			if others, err = apiwrite.Column[string](ctx, s.DB, "SELECT coalesce(status,'') FROM additional_destinations WHERE application_id=$1 ORDER BY id", s.ref.ID); err != nil {
				return false, err
			}
		}
		status = resourcestatus.DestinationStatus(status, others)
		return status != "" && !strings.HasPrefix(status, "exited"), nil
	}
	starting := false
	if err := s.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		starting, err = databaseops.LatestRunning(u, s.resource.UUID)
		return err
	}); err != nil || starting {
		return starting, err
	}
	parts, err := apiwrite.Column[string](ctx, s.DB, `SELECT coalesce(status,'')||CASE WHEN exclude_from_status THEN ':excluded' ELSE '' END FROM (
 SELECT 1 pos,id,status,exclude_from_status FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL AND NOT is_removed_from_compose
 UNION ALL SELECT 2,id,status,exclude_from_status FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL AND NOT is_removed_from_compose) parts ORDER BY pos,id`, s.ref.ID)
	status := resourcestatus.ServiceStatus(parts)
	return status != "" && !strings.Contains(status, "exited"), err
}

// containers lists the running containers on the main server. Docker Swarm removes a stack later, so it lists none.
func (s *source) containers(ctx context.Context) ([]string, error) {
	server := s.resource.Server
	if server == nil {
		return nil, stopping.ErrNoServer
	}
	if server.IsSwarm() {
		return nil, nil
	}
	kind, filters := "database", []string(nil)
	if s.isApplication() {
		kind, filters = "application", []string{"label=coolify.pullRequestId=0"}
	} else if s.isService() {
		kind = "service"
	}
	commands := stopping.OwnerCommands(kind, s.resource.UUID, filters, filters, "{{.Names}}")
	for i, command := range commands {
		commands[i] = strings.Replace(command, "docker ps -a", "docker ps", 1)
	}
	out, err := s.Remote.Run(ctx, server.Server.Server, commands, remote.Opts{})
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range strings.Lines(out.Text) {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// checkImage refuses to stop an application that Coolify would refuse to deploy again after the copy.
func (s *source) checkImage(ctx context.Context) error {
	if !s.isApplication() || s.resource.Server == nil {
		return nil
	}
	return s.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := models.Find[models.Application](models.WithTrashed(u.Ctx), s.ref.ID)
		if err != nil || app == nil {
			return err
		}
		missing, err := deployqueue.CheckImage(u, app, s.resource.Server.ID, 0)
		if err != nil || missing == nil {
			return err
		}
		return &stepError{missing.Message, stopFailed}
	})
}

// stop stops the source and checks that no container is left, so that the copy reads files that do not change.
func (s *source) stop(ctx context.Context) error {
	var before []string
	known := false
	if s.isApplication() {
		names, err := s.containers(ctx)
		before, known = names, err == nil
	}
	message, err := s.stopNow(ctx)
	if err != nil {
		return err
	}
	if message != "" {
		var after []string
		if s.isApplication() {
			after, _ = s.containers(ctx)
		}
		return &stepError{message, s.stopStep(before, known, after)}
	}
	after, err := s.containers(ctx)
	if err != nil {
		return &stepError{"Could not check that the containers stopped: " + err.Error(), stopFailed}
	}
	if len(after) > 0 {
		return &stepError{"These containers still run: " + strings.Join(after, ", "), s.stopStep(before, known, after)}
	}
	return nil
}

func (s *source) stopStep(before []string, known bool, after []string) step {
	if !s.isApplication() || len(after) == 0 {
		return stopFailed
	}
	if !known || slices.ContainsFunc(before, func(name string) bool { return !slices.Contains(after, name) }) {
		return partlyStopped
	}
	return stopFailed
}

func (s *source) stopNow(ctx context.Context) (string, error) {
	stops := stopping.Deps{Env: s.ServerEnv()}
	switch {
	case s.isApplication():
		application, err := stopping.LoadApplication(ctx, stops, s.ref.ID)
		if err != nil || application == nil {
			return "", errors.Join(err, live.ErrMissingModel)
		}
		failed, err := stops.Application(ctx, application, stopping.ApplicationOptions{})
		if err != nil || failed == nil {
			return "", err
		}
		return failed.String(), nil
	case s.isService():
		return stops.Service(ctx, s.resource, false, false)
	}
	raw, err := json.Marshal(map[string]any{"database": s.ref, "dockerCleanup": false})
	if err != nil {
		return "", err
	}
	return deploydb.Stop(ctx, s.Deps, raw)
}

// start starts the source again. It returns the reason when it cannot.
func (s *source) start(ctx context.Context) string {
	reason, err := "", error(nil)
	switch {
	case s.isApplication():
		reason, err = s.deploy(ctx, "")
	case s.isService():
		_, err = deploysvc.Start(ctx, s.Deps, s.ref.ID, false, false)
	default:
		var database *dbstart.Database
		starts := dbstart.Deps{Env: s.ServerEnv()}
		if database, err = dbstart.LoadWithTrashed(ctx, starts, s.ref.Model, s.ref.ID); err == nil {
			_, reason, err = starts.StartNow(ctx, database)
		}
	}
	if err != nil {
		return err.Error()
	}
	return reason
}

// deploy queues a deployment. It returns the reason when none is queued.
func (s *source) deploy(ctx context.Context, commit string) (string, error) {
	reason := ""
	err := s.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		// A queued job also finds an application in the trash.
		application, err := models.Find[models.Application](models.WithTrashed(u.Ctx), s.ref.ID)
		if err == nil && application == nil {
			err = live.ErrMissingModel
		}
		if err != nil {
			return err
		}
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		result, err := deployqueue.Queue(u, deployqueue.Request{Application: application, UUID: uuid, Commit: commit, SkipLimits: true, ApprovedConfiguration: s.configuration})
		if err == nil && result.Status != deployqueue.StatusQueued {
			if reason = result.Message; reason == "" {
				reason = "The deployment was not queued."
			}
		}
		return err
	})
	return reason, err
}

// recover starts the source again after a failure, and tells the team what happened.
func (s *source) recover(ctx context.Context, ran bool, cause error) error {
	name, failed := s.resource.Name, new(stepError)
	errors.As(cause, &failed)
	var message string
	switch {
	case failed.step == startFailed:
		return s.tell(ctx, fmt.Sprintf("Coolify copied the volume data of '%s' to its clone, but could not start '%s' again. Start it manually.", name, name), cause)
	case failed.step != 0:
		message = fmt.Sprintf("Coolify did not copy the volume data of '%s' to its clone, because stopping '%s' failed. The clone has no copied data.", name, name)
		left, err := s.containers(ctx)
		switch running := err == nil && len(left) > 0; {
		case running && s.isService():
			if err := deploysvc.StartStopped(ctx, s.Deps, s.ref.ID); err != nil {
				log.Print("live: cannot start the stopped containers of a service after a failed stop for a clone")
				message += fmt.Sprintf(" Some containers of '%s' are still running. Coolify could not start its stopped containers again. Start '%s' manually.", name, name)
			} else {
				message += fmt.Sprintf(" Some containers of '%s' were still running, so Coolify started its stopped containers again.", name)
			}
		case running && failed.step == partlyStopped:
			message += " " + s.redeploy(ctx)
		case running:
			message += fmt.Sprintf(" '%s' is still running.", name)
		default:
			message += s.startAgain(ctx)
		}
	default:
		message = fmt.Sprintf("Copying the volume data of '%s' to its clone failed. The clone may have no or partial data.", name)
		if ran {
			message += s.startAgain(ctx)
		}
	}
	return s.tell(ctx, message, cause)
}

func (s *source) startAgain(ctx context.Context) string {
	if s.start(ctx) != "" {
		log.Print("live: cannot start a resource again after a failed clone of its volumes")
		return fmt.Sprintf(" Coolify could not start '%s' again. Start it manually.", s.resource.Name)
	}
	return fmt.Sprintf(" Coolify started '%s' again.", s.resource.Name)
}

// redeploy brings back the stopped containers of an application with the version that ran before.
func (s *source) redeploy(ctx context.Context) string {
	name, commit := s.resource.Name, ""
	rows, err := s.DB.QueryContext(ctx, `SELECT commit FROM application_deployment_queues WHERE application_id=$1 AND status='finished' AND pull_request_id=0
 AND commit IS NOT NULL AND commit<>'HEAD' ORDER BY updated_at DESC, id DESC LIMIT 1`, fmt.Sprint(s.ref.ID))
	if err == nil {
		for rows.Next() {
			err = rows.Scan(&commit)
		}
		err = errors.Join(err, rows.Err(), rows.Close())
	}
	reason := ""
	if err == nil {
		reason, err = s.deploy(ctx, commit)
	}
	if err != nil || reason != "" {
		log.Print("live: cannot queue a deployment after a failed stop for a clone")
		return fmt.Sprintf("Some containers of '%s' stopped and others are still running. Coolify could not queue a redeploy of '%s' to bring back its stopped containers. Redeploy it manually.", name, name)
	}
	sentence := fmt.Sprintf("Some containers of '%s' stopped and others were still running, so Coolify started a redeploy of '%s' to bring back its stopped containers", name, name)
	if commit == "" {
		return sentence + ". Coolify could not find the commit that ran before, so the redeploy uses the configured commit or image tag."
	}
	return sentence + " with the commit that ran before (" + commit + ")."
}

func (s *source) tell(ctx context.Context, message string, cause error) error {
	if s.resource.TeamID == nil {
		return nil
	}
	return s.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
		"notifiable": handoff.Model("Team", *s.resource.TeamID), "message": message + " Error: " + remote.Redact(cause.Error(), nil, nil), "success": false,
	}})
}

func finalize(ctx context.Context, d *live.Deps, resource, destination handoff.ModelRef) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		moved, err := find(u, resource)
		if err != nil {
			return err
		}
		target, err := find(u, destination)
		if err != nil {
			return err
		}
		return cloneresource.ApplyDestination(u, moved, &cloneresource.Destination{Record: target})
	})
}
