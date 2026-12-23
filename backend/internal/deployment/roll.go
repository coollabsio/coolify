package deployment

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/golden"
)

// rollingHealthCheck emits the default HTTP probe used by the single-port
// Dockerfile and Docker image plans.
func (f helperInput) rollingHealthCheck() string {
	a := f.Application
	if !a.HealthCheck {
		return ""
	}
	path := "/" + strings.TrimLeft(a.HealthPath, "/")
	target := url.URL{Scheme: "http", Host: "localhost:" + a.Port, Path: path}
	endpoint := quote(strings.ReplaceAll(target.String(), "$", "$$"))
	command := "curl -s -X 'GET' -f " + endpoint + " > /dev/null || wget -q -O- " + endpoint + " > /dev/null || exit 1"
	return fmt.Sprintf(`        healthcheck:
            test:
                - CMD-SHELL
                - %s
            interval: 5s
            timeout: 5s
            retries: 10
            start_period: 5s
`, strconv.Quote(command))
}

// A rolling update never removes a container that appeared after the initial
// inventory. The deployed container itself also stays out of that set.
func (f helperInput) rollingUpdate(t *golden.Transport, batch func(string) golden.Reply, sudo, container, before string) error {
	if !f.newContainerHealthy(t, batch, container) {
		batch("docker stop --time=30 " + quote(container))
		return errors.New("failed: Deployment failed. Removing the new version of your application.")
	}
	app := f.Application.UUID
	query := containerQuery(app, sudo)
	running := oldContainers(batch(query).Stdout, app, container, true)
	timeout := 30
	if len(running) > 0 {
		names := quote(container)
		for _, name := range running {
			names += " " + quote(name)
		}
		labels := batch("docker inspect --format '{{json .Config.Labels}}' " + names)
		changed, addedRetry := proxyChanges(labels.Stdout)
		if addedRetry {
			timeout = 0
		} else if !changed {
			t.Sleep(5 * time.Second)
		}
	}
	existing := oldContainers(before, app, container, false)
	for _, name := range oldContainers(batch(query).Stdout, app, container, false) {
		if slices.Contains(existing, name) {
			batch(fmt.Sprintf("docker stop --time=%d %s", timeout, quote(name)))
			batch(removeHelper(name))
		}
	}
	return nil
}

// The default HTTP probe is polled until Docker reports a terminal state.
// For image-defined probes the Docker inspect fields use nanoseconds.
func (f helperInput) newContainerHealthy(t *golden.Transport, batch func(string) golden.Reply, container string) bool {
	inspect := func(field string) string {
		return strings.TrimSpace(batch("docker inspect --format='{{json ." + field + "}}' " + quote(container)).Stdout)
	}
	interval, timeout, start, retries := 5, 5, 5, 10
	if !f.Application.HealthCheck {
		if f.Application.Pack != "dockerimage" {
			return true
		}
		var probe struct {
			Test                           []string
			Interval, Timeout, StartPeriod time.Duration
			Retries                        int
		}
		if json.Unmarshal([]byte(inspect("Config.Healthcheck")), &probe) != nil || len(probe.Test) == 0 || strings.EqualFold(probe.Test[0], "NONE") {
			return true
		}
		seconds := func(d time.Duration, fallback int) int {
			if d <= 0 {
				return fallback
			}
			return max(1, int(d/time.Second))
		}
		interval, timeout, start = seconds(probe.Interval, 30), seconds(probe.Timeout, 30), seconds(probe.StartPeriod, 0)
		retries = probe.Retries
		if retries <= 0 {
			retries = 3
		}
	}
	maxWait := start + (retries+1)*(interval+timeout)
	began := t.Now
	// The fake clock can be frozen. Limit attempts as the deployment job does.
	for attempt := 0; attempt <= maxWait; attempt++ {
		status := strings.Trim(inspect("State.Health.Status"), "\"")
		inspect("State.Health.Log")
		if status == "healthy" {
			return true
		}
		remaining := maxWait - int(t.Now.Sub(began)/time.Second)
		if status == "unhealthy" || remaining <= 0 || attempt == maxWait {
			if status == "unhealthy" || status == "starting" {
				batch("timeout -k 5s 30s docker logs -n 100 " + quote(container))
			}
			return false
		}
		t.Sleep(time.Duration(min(interval, remaining)) * time.Second)
	}
	return false
}

// Only base deployments with the exact application UUID qualify for cleanup.
func oldContainers(output, app, current string, runningOnly bool) []string {
	var names []string
	for _, line := range strings.Split(output, "\n") {
		var row struct{ Names, State, Labels string }
		if json.Unmarshal([]byte(line), &row) != nil || !identifier.MatchString(row.Names) || row.Names == current || runningOnly && row.State != "running" {
			continue
		}
		labels := strings.Split(row.Labels, ",")
		preview := slices.ContainsFunc(labels, func(label string) bool {
			return strings.HasPrefix(label, "coolify.pullRequestId=") && label != "coolify.pullRequestId=0"
		})
		if !preview && slices.Contains(labels, "coolify.applicationUuid="+app) && !slices.Contains(names, row.Names) {
			names = append(names, row.Names)
		}
	}
	return names
}

// Traefik cannot combine old and new routers with different retry labels.
// Skip the grace period only on the first deployment that adds retry labels.
func proxyChanges(output string) (changed, addedRetry bool) {
	var first map[string]string
	for i, line := range strings.Split(strings.TrimSpace(output), "\n") {
		var labels map[string]string
		if json.Unmarshal([]byte(line), &labels) != nil {
			labels = nil
		}
		retry := false
		for key := range labels {
			if !strings.HasPrefix(key, "traefik.") && !strings.HasPrefix(key, "caddy") {
				delete(labels, key)
			}
			if strings.HasPrefix(key, "traefik.http.middlewares.retry-") && strings.HasSuffix(key, ".retry.attempts") {
				retry = true
			}
		}
		if i == 0 {
			first, addedRetry = labels, retry
		} else {
			changed = changed || !maps.Equal(first, labels)
			addedRetry = addedRetry && !retry
		}
	}
	return changed, changed && addedRetry
}
