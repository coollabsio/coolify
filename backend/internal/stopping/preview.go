package stopping

import (
	"context"
	"errors"

	"app/internal/remote"
)

// PreviewOptions are the arguments of StopApplicationPreview::handle(). The zero value removes the containers and resets
// the restart count.
type PreviewOptions struct{ KeepRestartCount, KeepContainers bool }

// Preview is StopApplicationPreview: it stops the containers of a preview deployment. found is false without the preview.
func (d Deps) Preview(ctx context.Context, id int64, o PreviewOptions) (found bool, err error) {
	var application, pullRequest int64
	if found, err = d.preview(ctx, id, &application, &pullRequest); err != nil || !found {
		return found, err
	}
	if pullRequest < 1 {
		return true, nil // Number 0 selects the production containers.
	}
	app, err := LoadApplication(ctx, d, application)
	if err != nil {
		return true, err
	}
	if app == nil {
		return true, errors.New("the application of the preview is gone")
	}
	if app.Server == nil {
		return true, ErrNoServer
	}
	if err := d.expectStop(ctx, `App\Models\ApplicationPreview`, id, app.GracePeriod); err != nil {
		return true, err
	}
	containers, err := d.ApplicationContainers(ctx, app.Server, app.UUID, pullRequest, false)
	if err != nil {
		return true, err
	}
	for _, container := range containers {
		name := remote.Quote(container.Names)
		commands := []string{StopCommand(app.GracePeriod, name, app.Server.DockerVersion)}
		if !o.KeepContainers {
			commands = append(commands, "docker rm -f "+name)
		}
		if _, err := d.Remote.Run(ctx, app.Server.Server.Server, commands, remote.Opts{IgnoreErrors: true}); err != nil {
			return true, err
		}
	}
	if err := d.markExited(ctx, "application_previews", "id=$2", id); err != nil {
		return true, err
	}
	if !o.KeepRestartCount {
		if err := d.resetRestarts(ctx, "application_previews", "id=$2", true, id); err != nil {
			return true, err
		}
	}
	d.statusChanged(ctx, app.TeamID)
	return true, nil
}

func (d Deps) preview(ctx context.Context, id int64, application, pullRequest *int64) (bool, error) {
	rows, err := d.DB.QueryContext(ctx, `SELECT application_id, pull_request_id FROM application_previews WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return false, rows.Err()
	}
	return true, rows.Scan(application, pullRequest)
}
