// Package containerstatus turns the containers of a server into the status of its applications, previews, services
// and databases. It ports App\Services\ContainerStatusAggregator, App\Actions\Docker\GetContainersStatus,
// App\Actions\Shared\ComplexStatusCheck and the status part of App\Jobs\PushServerUpdateJob.
package containerstatus

import (
	"strings"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/resourcestatus"
)

// aggregateContainers is aggregateFromContainers() for the output of docker inspect.
func aggregateContainers(containers []Container) string {
	statuses := make([]string, len(containers))
	for i, c := range containers {
		state, found := c.path("State", "Status").(string)
		if !found {
			state = "exited"
		}
		// The health counts only for a running container.
		if state == "running" {
			switch health := c.path("State", "Health", "Status"); health {
			case nil:
				state += ":unknown"
			case "unhealthy", "starting":
				state += ":" + health.(string)
			}
		}
		statuses[i] = state
	}
	return resourcestatus.Aggregate(statuses, false)
}

// excludedSuffix marks the status of a resource whose containers are all excluded from the health check.
func excludedSuffix(status string) string {
	for _, state := range []string{"degraded", "paused", "starting"} {
		if strings.HasPrefix(status, state) {
			return state + ":excluded"
		}
	}
	if strings.HasPrefix(status, "exited") {
		return "exited"
	}
	return status + ":excluded"
}

// excludedServices are the Compose services that do not count for the status. A file that does not parse excludes none.
func excludedServices(composeFile string) map[string]bool {
	excluded := map[string]bool{}
	if composeFile == "" || composeFile == "0" {
		return excluded
	}
	document, err := yaml.Parse(composeFile, yaml.DefaultMaxAliases)
	root, ok := document.(*php.Array)
	if err != nil || !ok {
		return excluded
	}
	services, ok := root.Get("services").(*php.Array)
	if !ok {
		return excluded
	}
	for _, name := range services.Keys() {
		service, _ := services.Get(name).(*php.Array)
		if service != nil && (php.Truthy(service.Get("exclude_from_hc")) || service.Get("restart") == "no") {
			excluded[php.String(name)] = true
		}
	}
	return excluded
}

// containerStatuses are the statuses of the containers of one resource by service name. A replica has "#<number>".
type containerStatuses struct {
	names  []string
	status map[string]string
}

func (s *containerStatuses) put(name, status string) {
	if s.status == nil {
		s.status = map[string]string{}
	}
	if _, found := s.status[name]; !found {
		s.names = append(s.names, name)
	}
	s.status[name] = status
}

func (s *containerStatuses) all(keep func(name string) bool) []string {
	var list []string
	for _, name := range s.names {
		if keep == nil || keep(name) {
			list = append(list, s.status[name])
		}
	}
	return list
}

func (s *containerStatuses) allExited() bool {
	for _, status := range s.status {
		if !strings.Contains(status, "exited") {
			return false
		}
	}
	return true
}

// aggregate is aggregateForCompose().
func (s *containerStatuses) aggregate(composeFile string) string {
	excluded := excludedServices(composeFile)
	relevant := s.all(func(name string) bool {
		service, _, _ := strings.Cut(name, "#")
		return !excluded[service]
	})
	if len(relevant) == 0 {
		return excludedSuffix(resourcestatus.Aggregate(s.all(nil), false))
	}
	return resourcestatus.Aggregate(relevant, true)
}
