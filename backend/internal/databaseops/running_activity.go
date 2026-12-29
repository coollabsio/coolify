package databaseops

import "app/internal/apiwrite"

// RunningActivity is ResourceStartActivity::latestRunning(): the id of the start that runs now. uuid can also be a service.
func RunningActivity(u *apiwrite.Unit, uuid string) (id int64, running bool, err error) {
	latest, err := list(u, `true ORDER BY created_at DESC LIMIT 1`, uuid)
	if err != nil || len(latest) == 0 || !latest[0].active() || latest[0].stale(u) {
		return 0, false, err
	}
	return latest[0].id, true, nil
}
