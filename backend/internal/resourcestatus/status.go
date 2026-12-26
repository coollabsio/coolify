// Package resourcestatus combines the statuses of containers and servers into the status of a resource.
package resourcestatus

import (
	"slices"
	"strings"
)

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

// Match Service::containerStatus and ContainerStatusAggregator::aggregateFromStrings.
func ServiceStatus(parts []string) string {
	if len(parts) == 0 {
		return "unknown:unknown:excluded"
	}
	excludedOnly := !slices.ContainsFunc(parts, func(s string) bool { return !strings.Contains(s, ":excluded") })
	var running, unhealthy, unknown, warming, exited, starting, paused, dead bool
	for _, part := range parts {
		s, _, excluded := strings.Cut(part, ":excluded")
		if excluded != excludedOnly {
			continue
		}
		switch {
		case strings.Contains(s, "degraded"), strings.Contains(s, "restarting"):
			return withExclusion("degraded:unhealthy", excludedOnly)
		case strings.Contains(s, "running"):
			running = true
			unhealthy = unhealthy || strings.Contains(s, "unhealthy")
			warming = warming || strings.Contains(s, "starting")
			unknown = unknown || strings.Contains(s, "unknown")
		case strings.Contains(s, "exited"):
			exited = true
		case strings.Contains(s, "created"), strings.Contains(s, "starting"):
			starting = true
		case strings.Contains(s, "paused"):
			paused = true
		case strings.Contains(s, "dead"), strings.Contains(s, "removing"):
			dead = true
		}
	}
	status := "exited"
	switch {
	case running && exited:
		status = "degraded:unhealthy"
	case running && starting:
		status = "starting:unknown"
	case running && unhealthy:
		status = "running:unhealthy"
	case running && warming:
		status = "running:starting"
	case running && unknown:
		status = "running:unknown"
	case running:
		status = "running:healthy"
	case dead:
		status = "degraded:unhealthy"
	case paused:
		status = "paused:unknown"
	case starting:
		status = "starting:unknown"
	}
	return withExclusion(status, excludedOnly)
}

func withExclusion(status string, excluded bool) string {
	if excluded && status != "exited" {
		return status + ":excluded"
	}
	return status
}
