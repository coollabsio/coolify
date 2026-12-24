package databaseops

import "app/internal/apiwrite"

// Running reports a start, restart or import that is reserved, queued or in progress. Unlike Busy, it changes nothing.
func Running(u *apiwrite.Unit, uuid string) (bool, error) {
	cache, err := u.Cache()
	if err != nil {
		return false, err
	}
	if _, held, err := cache.Get(u.Ctx, key(uuid)); err != nil || held {
		return held, err
	}
	activities, err := list(u, `properties->>'operation' IN ('`+Start+`','`+Import+`') AND properties->>'status' IN ('queued','in_progress') ORDER BY id`, uuid)
	if err != nil {
		return false, err
	}
	for _, a := range activities {
		if !a.stale(u) {
			return true, nil
		}
	}
	return LatestRunning(u, uuid)
}

// LatestRunning is ResourceStartActivity::latestRunning() !== null. uuid can also be a service or an application.
func LatestRunning(u *apiwrite.Unit, uuid string) (bool, error) {
	latest, err := list(u, `true ORDER BY created_at DESC LIMIT 1`, uuid)
	return err == nil && len(latest) > 0 && latest[0].active() && !latest[0].stale(u), err
}
