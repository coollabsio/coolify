package databaseops

import (
	"strconv"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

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

// Live reports whether the team has an activity of one operation that still runs. It marks stale activities as failed.
func Live(u *apiwrite.Unit, uuid, operation string, team int64) (bool, error) {
	return failStale(u, `properties->>'operation'=$2 AND properties->>'team_id'=$3`, uuid, operation, strconv.FormatInt(team, 10))
}

func failStale(u *apiwrite.Unit, where sqltext.SQL, args ...any) (live bool, _ error) {
	activities, err := list(u, where+` AND properties->>'status' IN ('queued','in_progress') ORDER BY id`, args...)
	for _, a := range activities {
		if !a.stale(u) {
			live = true
		} else if err := a.fail(u, staleMessage); err != nil {
			return false, err
		}
	}
	return live, err
}
