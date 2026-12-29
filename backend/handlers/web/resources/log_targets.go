package resources

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
)

// logContainer is one container of docker ps, with the fields that the selection reads.
type logContainer struct {
	id, name, state string
	labels          map[string]string
	server          *logServer
	serverIndex     int
	service         string
	deployment      string
}

// parseLogContainers is format_docker_command_output_to_json() without the containers that are listed twice.
func parseLogContainers(output string) []logContainer {
	var out []logContainer
	seen := map[string]bool{}
	for line := range strings.SplitSeq(output, "\n") {
		if !strings.HasPrefix(line, "{") { // A warning of the server is no container.
			continue
		}
		var c struct{ ID, Names, State, Labels string }
		if json.Unmarshal([]byte(line), &c) != nil {
			return nil // The list is cut.
		}
		if seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		out = append(out, logContainer{id: c.ID, name: c.Names, state: c.State, labels: dockerLabels(c.Labels)})
	}
	return out
}

// dockerLabels is format_docker_labels_to_json().
func dockerLabels(text string) map[string]string {
	first, _, _ := strings.Cut(strings.TrimLeft(text, "\n"), "\n")
	labels := map[string]string{}
	for label := range strings.SplitSeq(first, ",") {
		if name, value, ok := strings.Cut(label, "="); ok {
			labels[name] = value
		}
	}
	return labels
}

var containerName = apiwrite.Regex(`/\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z/`)

func deploymentID(text string) string {
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return "0"
	}
	number, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return strconv.FormatInt(1<<63-1, 10)
	}
	return strconv.FormatInt(number, 10)
}

func serviceName(c logContainer) string {
	for _, label := range []string{"com.docker.compose.service", "coolify.name"} {
		if name := phpvalue.Trim(c.labels[label]); name != "" {
			return name
		}
	}
	name := c.name
	if end := strings.LastIndex(name, "-"); end >= 0 {
		name = name[:end]
	}
	return cmp.Or(apiwrite.Headline(name), c.name)
}

type logSource struct {
	server    *logServer
	container string
	label     string
}

func (s logSource) props() inertia.Props {
	return inertia.P("server", s.server.UUID, "container", s.container, "label", s.label)
}

// selectLogs is RuntimeLogTargets::select(): it groups the containers of all servers into deployments and services.
func selectLogs(servers []*logServer, deployment, service string, grouped bool) (inertia.Props, []logSource) {
	var containers []logContainer
	index := 0
	for _, server := range servers {
		if len(server.containers) == 0 {
			continue
		}
		for _, c := range server.containers {
			if !containerName.Match(c.name) {
				continue
			}
			c.server, c.serverIndex, c.service, c.deployment = server, index, serviceName(c), "0"
			c.state = cmp.Or(strings.ToLower(phpvalue.Trim(c.state)), "running")
			if grouped {
				c.deployment = deploymentID(c.labels["coolify.pullRequestId"])
			}
			containers = append(containers, c)
		}
		index++
	}
	if len(containers) == 0 {
		return inertia.P("deployments", []any{}, "services", []any{}, "deployment", "0", "service", "", "sources", []any{}, "streamKey", ""), nil
	}
	chosen, deployments := "0", []inertia.Props{}
	if grouped {
		var ids []string
		for _, c := range containers {
			if !slices.Contains(ids, c.deployment) {
				ids = append(ids, c.deployment)
			}
		}
		slices.SortStableFunc(ids, func(a, b string) int {
			switch {
			case a == "0":
				return -1
			case b == "0":
				return 1
			}
			return cmp.Compare(apiwrite.Int(b), apiwrite.Int(a))
		})
		if chosen = ids[0]; slices.Contains(ids, deploymentID(deployment)) {
			chosen = deploymentID(deployment)
		}
		for _, id := range ids {
			label := "Production"
			if id != "0" {
				label = "PR #" + id
			}
			deployments = append(deployments, statusOption(id, label, statesOf(containers, func(c logContainer) bool { return c.deployment == id })))
		}
	}
	visible := slices.DeleteFunc(slices.Clone(containers), func(c logContainer) bool { return c.deployment != chosen })
	var names []string
	for _, c := range visible {
		if !slices.Contains(names, c.service) {
			names = append(names, c.service)
		}
	}
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(phpvalue.ASCIILower(a), phpvalue.ASCIILower(b)) })
	picked := service
	if service == "" || !slices.Contains(names, service) {
		picked = names[0]
		if running := slices.IndexFunc(names, func(name string) bool {
			return slices.ContainsFunc(visible, func(c logContainer) bool { return c.service == name && c.state == "running" })
		}); running >= 0 {
			picked = names[running]
		}
	}
	services := []inertia.Props{}
	for _, name := range names {
		states := statesOf(visible, func(c logContainer) bool { return c.service == name })
		option := statusOption(name, name, states)
		if len(states) > 1 {
			option = append(option, inertia.P("description", strconv.Itoa(len(states))+" containers")...)
		}
		services = append(services, option)
	}
	sources := sourcesOf(slices.DeleteFunc(visible, func(c logContainer) bool { return c.service != picked }))
	if len(names) < 2 {
		picked = ""
	}
	list, keys := []inertia.Props{}, []string{}
	for _, source := range sources {
		list, keys = append(list, source.props()), append(keys, source.server.UUID+":"+source.container)
	}
	return inertia.P("deployments", deployments, "services", services, "deployment", chosen, "service", picked, "sources", list, "streamKey", strings.Join(keys, "|")), sources
}

func statesOf(containers []logContainer, keep func(logContainer) bool) []string {
	var states []string
	for _, c := range containers {
		if keep(c) {
			states = append(states, c.state)
		}
	}
	return states
}

func statusOption(value, label string, states []string) inertia.Props {
	live, problems := false, []string{}
	for _, state := range states {
		live = live || slices.Contains([]string{"running", "starting", "restarting", "degraded"}, state)
		if state != "running" && !slices.Contains(problems, state) {
			problems = append(problems, state)
		}
	}
	dot, caption := "warning", "Degraded"
	switch {
	case len(problems) == 0:
		return inertia.P("value", value, "label", label, "dot", "success")
	case !live:
		dot, caption = "error", "Stopped"
	case len(problems) == 1 && slices.Contains([]string{"starting", "restarting"}, problems[0]):
		caption = apiwrite.Headline(problems[0])
	}
	return inertia.P("value", value, "label", label, "dot", dot, "state", caption)
}

func sourcesOf(containers []logContainer) []logSource {
	slices.SortStableFunc(containers, func(a, b logContainer) int {
		return cmp.Or(cmp.Compare(a.serverIndex, b.serverIndex), strings.Compare(a.name, b.name))
	})
	onServer := map[string]int{}
	for _, c := range containers {
		onServer[c.server.UUID]++
	}
	var sources []logSource
	for _, c := range containers {
		label := c.name
		if len(onServer) > 1 {
			if label = cmp.Or(phpvalue.Trim(c.server.Name), c.server.UUID); onServer[c.server.UUID] > 1 {
				label += " " + c.name
			}
		}
		sources = append(sources, logSource{c.server, c.name, label})
	}
	repeat := func(change func(*logSource)) {
		counts := map[string]int{}
		for _, source := range sources {
			counts[source.label]++
		}
		for i := range sources {
			if counts[sources[i].label] > 1 {
				change(&sources[i])
			}
		}
	}
	repeat(func(s *logSource) {
		if !strings.Contains(s.label, s.container) {
			s.label = phpvalue.Trim(s.label + " " + s.container)
		}
	})
	repeat(func(s *logSource) { s.label += " " + s.server.UUID[:min(8, len(s.server.UUID))] })
	return sources
}
