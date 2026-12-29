package containerstatus

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
)

// Container is one container of a Sentinel report, or of docker inspect.
type Container struct{ *apiwrite.Map }

func (c Container) path(keys ...string) any {
	var value any = c.Map
	for _, key := range keys {
		m, ok := value.(*apiwrite.Map)
		if !ok || m == nil {
			return nil
		}
		value = m.Get(key)
	}
	return value
}

func containersOf(value any) []Container {
	var values []any
	switch v := value.(type) {
	case []any:
		values = v
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			values = append(values, v.Get(key))
		}
	}
	containers := make([]Container, 0, len(values))
	for _, item := range values {
		m, _ := item.(*apiwrite.Map)
		containers = append(containers, Container{m})
	}
	return containers
}

// labels are the Docker labels of a container.
type labels struct{ *apiwrite.Map }

func labelsOf(value any) labels {
	m, _ := value.(*apiwrite.Map)
	return labels{m}
}

func (l labels) text(name string) string { return apiwrite.String(l.Get(name)) }

func (l labels) filled(name string) bool { return !apiwrite.Blank(l.Get(name)) }

func (l labels) isOf(kind string) bool {
	return l.filled("coolify."+kind+"Uuid") || l.filled("coolify."+kind+"Id")
}

// oneOff tells whether the container is from docker compose run.
func (l labels) oneOff() bool {
	return slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(strings.TrimSpace(l.text("com.docker.compose.oneoff"))))
}

// owner is containerOwnerUuid(): older containers have the UUID only as the name of their Compose project.
func (l labels) owner(kind string) string {
	if name := "coolify." + kind + "Uuid"; l.filled(name) {
		return l.text(name)
	}
	if !l.Has("coolify." + kind + "Id") {
		return ""
	}
	for _, name := range []string{"com.docker.compose.project", "com.docker.stack.namespace"} {
		if l.Get(name) != nil {
			if l.filled(name) {
				return l.text(name)
			}
			break
		}
	}
	return ""
}

// serviceKey is composeContainerStatusKey().
func (l labels) serviceKey(service string) string {
	if number := l.Get("com.docker.compose.container-number"); apiwrite.Int(number) > 1 {
		return service + "#" + apiwrite.String(number)
	}
	return service
}

// application is resolveContainerOwner() for applications.
func (l labels) application(applications []*Resource) *Resource {
	if uuid := l.owner("application"); uuid != "" {
		for _, app := range applications {
			if app.UUID == uuid {
				return app
			}
		}
	}
	if l.filled("coolify.applicationUuid") || !l.Has("coolify.applicationId") {
		return nil
	}
	for _, app := range applications {
		if app.UUID == "" {
			continue
		}
		name := regexp.MustCompile(`(?:^|-)` + regexp.QuoteMeta(app.UUID) + `(?:-|\n?$)`)
		if name.MatchString(l.text("com.docker.compose.service")) || name.MatchString(l.text("coolify.name")) {
			return app
		}
	}
	return nil
}

// part is resolveServiceContainerOwner(): the application or the database of a service that has the container.
func (l labels) part(services []*Service) (*Service, *Resource) {
	uuid := l.owner("service")
	index := slices.IndexFunc(services, func(s *Service) bool { return uuid != "" && s.UUID == uuid })
	if index < 0 {
		return nil, nil
	}
	service := services[index]
	parts, others := service.Applications, service.Databases
	if l.text("coolify.service.subType") == "database" {
		parts, others = others, parts
	}
	named := func(r *Resource) bool { return r.Name == l.text("com.docker.compose.service") }
	if l.filled("coolify.service.subUuid") {
		if part := find(parts, func(r *Resource) bool { return r.UUID == l.text("coolify.service.subUuid") }); part != nil {
			if kind := l.text("coolify.service.subType"); kind != "application" && kind != "database" {
				return service, nil
			}
			return service, part
		}
	}
	// A part that was converted after the start of its container keeps its Compose service name.
	if part := find(parts, named); part != nil {
		return service, part
	}
	if part := find(others, named); part != nil {
		return service, part
	}
	if id := l.Get("coolify.service.subId"); !l.filled("coolify.service.subUuid") && isNumeric(id) {
		return service, find(parts, func(r *Resource) bool { return r.ID == apiwrite.Int(id) })
	}
	return service, nil
}

var numericText = regexp.MustCompile(`^\s*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?\s*$`)

func isNumeric(value any) bool {
	switch v := value.(type) {
	case int, int64, float64:
		return true
	case string:
		return numericText.MatchString(v)
	}
	return false
}
