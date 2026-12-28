// Package resourcestatus combines the statuses of containers and servers into the status of a resource.
package resourcestatus

import (
	"slices"
	"strings"
)

// DestinationStatus is the status accessor of a database, and of an application with its status on the additional servers.
func DestinationStatus(main string, replicas []string) string {
	if len(replicas) == 0 {
		if state, rest, ok := strings.Cut(main, "("); ok {
			health, _, _ := strings.Cut(rest, ")")
			return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
		}
		if state, health, ok := strings.Cut(main, ":"); ok {
			return strings.TrimSpace(state) + ":" + strings.TrimSpace(health)
		}
		return main + ":unhealthy"
	}
	state, health, ok := strings.Cut(main, ":")
	if !ok {
		health = main
	}
	overall, condition := state, health
	for _, replica := range replicas {
		s, h, hasHealth := strings.Cut(replica, ":")
		if s != state {
			overall = "degraded"
		}
		if hasHealth && h != health {
			condition = "unhealthy"
		}
	}
	return overall + ":" + condition
}

// ServiceStartingUntil is the time until which the service r counts as starting, as SQL. It is NULL for a service without a
// running operation. databaseops.LatestRunning is the same rule in Go.
const ServiceStartingUntil = `(SELECT CASE properties->>'status' WHEN 'queued' THEN COALESCE(updated_at,created_at)+interval '600 seconds'
  WHEN 'in_progress' THEN COALESCE(updated_at,created_at)+interval '900 seconds' END
  FROM activity_log WHERE properties->>'type_uuid'=r.uuid ORDER BY created_at DESC LIMIT 1)`

// ServiceStatus is Service::containerStatus for the statuses of its parts.
func ServiceStatus(parts []string) string {
	if len(parts) == 0 {
		return "unknown:unknown:excluded"
	}
	excludedOnly := !slices.ContainsFunc(parts, func(s string) bool { return !strings.Contains(s, ":excluded") })
	var counted []string
	for _, part := range parts {
		if status, _, excluded := strings.Cut(part, ":excluded"); excluded == excludedOnly {
			counted = append(counted, status)
		}
	}
	status := Aggregate(counted, false)
	if excludedOnly && status != "exited" {
		return status + ":excluded"
	}
	return status
}

// Aggregate is ContainerStatusAggregator::aggregateFromStrings(). keepRestarting shows a restarting container as such, not as
// degraded.
func Aggregate(statuses []string, keepRestarting bool) string {
	var running, restarting, unhealthy, unknown, warming, exited, starting, paused, dead, degraded bool
	for _, status := range statuses {
		has := func(word string) bool { return strings.Contains(status, word) }
		switch {
		case has("degraded"):
			degraded = true
		case has("restarting"):
			restarting = true
		case has("running"):
			running = true
			unhealthy = unhealthy || has("unhealthy")
			unknown = unknown || has("unknown")
			warming = warming || has("starting")
		case has("exited"):
			exited = true
		case has("created"), has("starting"):
			starting = true
		case has("paused"):
			paused = true
		case has("dead"), has("removing"):
			dead = true
		}
	}
	switch {
	case degraded:
		return "degraded:unhealthy"
	case restarting && keepRestarting:
		return "restarting:unknown"
	case restarting, running && exited:
		return "degraded:unhealthy"
	case running && starting:
		return "starting:unknown"
	case running && unhealthy:
		return "running:unhealthy"
	case running && warming:
		return "running:starting"
	case running && unknown:
		return "running:unknown"
	case running:
		return "running:healthy"
	case dead:
		return "degraded:unhealthy"
	case paused:
		return "paused:unknown"
	case starting:
		return "starting:unknown"
	}
	return "exited"
}
