// Package deploysvc runs the queued start, stop and restart actions of services, and the stop of applications.
package deploysvc

import (
	"context"
	"encoding/json"
	"errors"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

func init() {
	live.RegisterAction(`Application\StopApplication`, stopApplication)
	live.RegisterAction(`Application\StopApplicationOneServer`, stopOnServer)
	live.RegisterAction(`Application\StopApplicationPreview`, stopPreview)
	live.RegisterAction(`Service\StopService`, stopService)
	live.RegisterAction(`Service\StopServiceApplication`, stopServiceApplication)
	live.RegisterAction(`Service\RestartServiceApplication`, restartServiceApplication)
}

func stops(d *live.Deps) stopping.Deps {
	return stopping.Deps{Env: &serverstate.Env{
		DB: d.DB, Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud,
		Cache: remote.RedisCache{Values: d.Redis, Prefix: d.CachePrefix},
	}}
}

func stopApplication(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := struct {
		Application                                        handoff.ModelRef
		PreviewDeployments                                 bool
		DockerCleanup, ResetRestartCount, RemoveContainers bool
	}{DockerCleanup: true, ResetRestartCount: true, RemoveContainers: true}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	application, err := stopping.LoadApplication(ctx, stops(d), args.Application.ID)
	if err != nil {
		return err
	}
	if application == nil {
		return live.ErrMissingModel
	}
	// The action returns the errors of the servers, so the job succeeds.
	_, err = stops(d).Application(ctx, application, stopping.ApplicationOptions{
		Previews: args.PreviewDeployments, DockerCleanup: args.DockerCleanup,
		KeepRestartCount: !args.ResetRestartCount, KeepContainers: !args.RemoveContainers,
	})
	return err
}

func stopOnServer(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ Application, Server handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return stops(d).ApplicationOnServer(ctx, args.Application.ID, args.Server.ID)
}

func stopPreview(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := struct {
		Preview                            handoff.ModelRef
		ResetRestartCount, RemoveContainer bool
	}{ResetRestartCount: true, RemoveContainer: true}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	found, err := stops(d).Preview(ctx, args.Preview.ID, stopping.PreviewOptions{KeepRestartCount: !args.ResetRestartCount, KeepContainers: !args.RemoveContainer})
	if err == nil && !found {
		return live.ErrMissingModel
	}
	return err
}

func stopService(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := struct {
		Service                 handoff.ModelRef
		DeleteConnectedNetworks bool
		DockerCleanup           bool
	}{DockerCleanup: true}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	service, err := stopping.LoadResource(ctx, d.DB, "Service", args.Service.ID, nil)
	if err != nil {
		return err
	}
	if service == nil {
		return live.ErrMissingModel
	}
	// The action returns the message of a failed stop, so the job succeeds.
	_, err = stops(d).Service(ctx, service, args.DeleteConnectedNetworks, args.DockerCleanup)
	return err
}

// loadPart reads a part with its service.
func loadPart(ctx context.Context, d *live.Deps, ref handoff.ModelRef) (*stopping.ServicePart, *stopping.Resource, error) {
	part, err := stopping.LoadServicePart(ctx, d.DB, ref.Model, ref.ID)
	if errors.Is(err, stopping.ErrNoPart) {
		return nil, nil, live.ErrMissingModel
	}
	if err != nil {
		return nil, nil, err
	}
	if !part.ServiceID.Valid {
		// A database of a Compose application has no service, and PHP reads a property of null.
		return nil, nil, errors.New("the part has no service")
	}
	service, err := stopping.LoadResource(ctx, d.DB, "Service", part.ServiceID.Int64, nil)
	if err == nil && service == nil {
		err = errors.New("the service was deleted")
	}
	return part, service, err
}

func stopServiceApplication(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := struct {
		ServiceApplication handoff.ModelRef
		ResetRestartCount  bool
		RemoveContainer    bool
	}{ResetRestartCount: true}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	part, service, err := loadPart(ctx, d, args.ServiceApplication)
	if err != nil {
		return err
	}
	return stops(d).ServicePart(ctx, service, part, args.ResetRestartCount, args.RemoveContainer)
}

func restartServiceApplication(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ ServiceApplication handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	part, service, err := loadPart(ctx, d, args.ServiceApplication)
	if err != nil {
		return err
	}
	return stops(d).RestartServicePart(ctx, service, part)
}
