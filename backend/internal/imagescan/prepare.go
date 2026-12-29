package imagescan

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"
)

// PrepareTimeout is the time limit of PrepareImageScannerJob.
const PrepareTimeout = prepareStep + updateStep + time.Hour + stepMargin + 2*shortStep

const (
	prepareStep = 1900 * time.Second
	week        = 7 * 24 * time.Hour
)

// PrepareKey is the cache key of the state that the server page shows.
func PrepareKey(server int64) string {
	return "image-scan-prepare:" + strconv.FormatInt(server, 10)
}

func zulu(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05Z") }

// Preparation pulls the scanner images and updates the vulnerability database. The state is in the cache.
type Preparation struct {
	*Scanner
	// Enabled reads the setting again, because it can change while the preparation runs.
	Enabled func(ctx context.Context) (bool, error)
	// Changed tells the open pages about a new state.
	Changed func(ctx context.Context) error
}

func isRunning(state string) bool { return state == "pulling" || state == "updating_database" }

// SetState stores the state pulling, updating_database, ready or failed. Without a step, a failure is on the running step.
func (p Preparation) SetState(ctx context.Context, state, failedStep string) error {
	key := PrepareKey(p.Server.ID)
	previous, _, err := p.Cache.Get(ctx, key)
	if err != nil {
		return err
	}
	if failedStep == "" && isRunning(previous) {
		failedStep = previous
	}
	keep := week
	if isRunning(state) {
		keep = time.Hour
		err = p.Cache.Forget(ctx, key+":failed-step")
	} else if state == "failed" && failedStep != "" {
		err = p.Cache.Put(ctx, key+":failed-step", failedStep, week)
	}
	if err == nil {
		err = p.Cache.Put(ctx, key, state, keep)
	}
	if err != nil {
		return err
	}
	return p.Changed(ctx)
}

// Prepare runs under the lock of the server.
func (p Preparation) Prepare(ctx context.Context) error {
	if on, err := p.stillEnabled(ctx); err != nil || !on {
		return err
	}
	if err := p.SetState(ctx, "pulling", ""); err != nil {
		return err
	}
	output, err := p.execute(ctx, p.prepare(), prepareStep)
	if err != nil {
		return err
	}
	pulled := parse(output)
	switch {
	case pulled.codes.Len() == 0:
		return p.SetState(ctx, "failed", "connection")
	case slices.ContainsFunc([]string{"pull-syft", "pull-grype", "pull-regctl"}, func(name string) bool { return !pulled.succeeded(name) }):
		return p.SetState(ctx, "failed", "pulling")
	case !pulled.succeeded("db-volume"):
		return p.SetState(ctx, "failed", "setup")
	}
	if on, err := p.stillEnabled(ctx); err != nil || !on {
		return err
	}
	if err := p.SetState(ctx, "updating_database", ""); err != nil {
		return err
	}
	if output, err = p.execute(ctx, p.dbUpdate(), updateStep); err != nil {
		return err
	}
	if !parse(output).succeeded("db-update") {
		return p.SetState(ctx, "failed", "")
	}
	if on, err := p.stillEnabled(ctx); err != nil || !on {
		return err
	}
	if err := p.storeDetails(ctx); err != nil {
		return err
	}
	return p.SetState(ctx, "ready", "")
}

func (p Preparation) stillEnabled(ctx context.Context) (bool, error) {
	on, err := p.Enabled(ctx)
	if err == nil && !on {
		key := PrepareKey(p.Server.ID)
		for _, name := range []string{"", ":failed-step", ":built-at", ":disk-used"} {
			err = errors.Join(err, p.Cache.Forget(ctx, key+name))
		}
	}
	return on, err
}

// storeDetails stores the date of the database and the disk use of the scanner for the server page.
func (p Preparation) storeDetails(ctx context.Context) error {
	key := PrepareKey(p.Server.ID)
	if err := errors.Join(p.Cache.Forget(ctx, key+":built-at"), p.Cache.Forget(ctx, key+":disk-used")); err != nil {
		return err
	}
	commands, err := p.dbStatus()
	if err != nil {
		return err
	}
	output, err := p.execute(ctx, commands, p.grypeStep())
	if err != nil {
		return err
	}
	if built := parse(output).builtAt(); !built.IsZero() {
		if err := p.Cache.Put(ctx, key+":built-at", zulu(built), week); err != nil {
			return err
		}
		if err := p.markReady(ctx); err != nil {
			return err
		}
	}
	if output, err = p.execute(ctx, p.diskUsage(), shortStep); err != nil {
		return err
	}
	if usage := parse(output); usage.sizes.Has("disk-db") || usage.sizes.Has("disk-sboms") {
		return p.Cache.Put(ctx, key+":disk-used", strconv.FormatInt(usage.size("disk-db")+usage.size("disk-sboms"), 10), week)
	}
	return nil
}

// markReady shows a scanner as ready that has a valid database and its images. A running preparation sets the state itself.
func (p Preparation) markReady(ctx context.Context) error {
	state, _, err := p.Cache.Get(ctx, PrepareKey(p.Server.ID))
	if err != nil || isRunning(state) {
		return err
	}
	images := p.image("syft") + " " + p.image("grype") + " " + p.image("regctl")
	output, err := p.execute(ctx, []string{p.removeContainer(), step("scanner-images", "docker image inspect "+images+" >/dev/null 2>&1")}, shortStep)
	if err != nil || !parse(output).succeeded("scanner-images") {
		return err
	}
	return errors.Join(p.Cache.Forget(ctx, PrepareKey(p.Server.ID)+":failed-step"), p.SetState(ctx, "ready", ""))
}
