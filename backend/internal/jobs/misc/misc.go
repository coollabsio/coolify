// Package misc has the live jobs that delete resources and servers, clean up Docker, scan images and manage GitHub runners.
package misc

import (
	"context"
	"log"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

// tell sends a GeneralNotification about a failure to a team. PHP skips it when the resource has no team.
func tell(ctx context.Context, d *live.Deps, team *int64, message string) error {
	if team == nil {
		return nil
	}
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Notifications\Internal\GeneralNotification`, Args: handoff.Args{
		"notifiable": handoff.Model("Team", *team), "message": message, "success": false}})
}

// stamp is the form in which Eloquent stores the current time.
func stamp(d *live.Deps) string { return d.Now().UTC().Format(time.DateTime) }

// run sends commands to a server. PHP ignores their errors with ignore.
func run(ctx context.Context, d *live.Deps, s *stopping.Server, ignore bool, commands ...string) (string, error) {
	out, err := d.Remote.Run(ctx, s.Server.Server, commands, remote.Opts{IgnoreErrors: ignore})
	return out.Text, err
}

func warn(format string, args ...any) { log.Printf("misc: "+format, args...) }
