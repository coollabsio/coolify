package deploy

import (
	"fmt"
	"math"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/remote"
)

func (d *deployment) healthyKey() string { return "deployment-new-version-healthy:" + d.uuid }

// markNewVersionHealthy is markNewVersionHealthy(). failed() starts with a fresh state, so this is not a field.
func (d *deployment) markNewVersionHealthy(healthy bool) {
	if healthy {
		d.check(d.env.Cache.Put(d.ctx, d.healthyKey(), "1", 24*time.Hour))
	} else {
		d.check(d.env.Cache.Forget(d.ctx, d.healthyKey()))
	}
}

// newVersionHealthy is newVersionIsHealthy().
func (d *deployment) newVersionHealthy() bool { return d.cached(d.healthyKey()) }

func (d *deployment) healthcheckDisabled() bool {
	return d.application.Get("health_check_enabled") == false
}

// healthCheck is health_check().
func (d *deployment) healthCheck() {
	if e := attempt(d.waitUntilHealthy); e != nil {
		throw(wrapped("Health check failed ("+e.class+"): "+e.message, e))
	}
}

func (d *deployment) waitUntilHealthy() {
	app := d.application
	image := d.buildPack == "dockerimage"
	if image && d.healthcheckDisabled() && php.Truthy(d.containerName) {
		// Without a Coolify healthcheck, the container runs the HEALTHCHECK of the image.
		d.run(command{text: "docker inspect --format='{{json .Config.Healthcheck}}' " + remote.Quote(d.containerName), hidden: true, save: "image_healthcheck", ignoreErrors: true})
		d.tx(func(u *apiwrite.Unit) error {
			return application.ReadImageHealthcheck(u, app, d.saved["image_healthcheck"])
		})
	}
	if d.healthcheckDisabled() {
		if app.Get("custom_healthcheck_found") == false {
			d.markNewVersionHealthy(true)
			return
		}
		source := "Dockerfile"
		if image {
			source = "image"
		}
		d.line("Using the custom healthcheck from the %s.", source)
	}
	if !php.Truthy(d.containerName) {
		return
	}
	pending := d.newContainerNames()
	replicas := len(pending)
	if replicas > 1 {
		d.line("Waiting for healthcheck to pass on the %d new replicas.", replicas)
	} else {
		d.line("Waiting for healthcheck to pass on the new container.")
	}
	if php.Truthy(d.healthcheckURL) {
		// A command can hold credentials, so only users who can change the application see it.
		label, secret := "Healthcheck URL", app.Text("health_check_type") == "cmd"
		if secret {
			label = "Healthcheck command"
		}
		d.entry(deployqueue.Entry{Text: label + " (inside the container): " + d.healthcheckURL, Sensitive: secret})
	}
	// Docker does not count failed probes in the start period, and a probe that starts before its end does not count
	// either, so there is time for one more probe than the retries.
	number := func(field string, least int64) int64 { return max(least, apiwrite.Int(app.Get("health_check_"+field))) }
	startPeriod, interval := number("start_period", 0), number("interval", 1)
	limit := startPeriod + (number("retries", 1)+1)*(interval+number("timeout", 0))
	counter, started := int64(1), d.Now()
	status := ""
poll:
	for {
		name := remote.Quote(pending[0])
		d.run(command{text: "docker inspect --format='{{json .State.Health.Status}}' " + name, hidden: true, save: "health_check", replace: true},
			command{text: "docker inspect --format='{{json .State.Health.Log}}' " + name, hidden: true, save: "health_check_logs", replace: true})
		elapsed := int64(d.Now().Sub(started) / time.Second)
		note := ""
		if elapsed < startPeriod {
			note = ", start period, failures do not count"
		}
		replica := fmt.Sprintf("Replica %d of %d", replicas-len(pending)+1, replicas)
		text := fmt.Sprintf("Attempt %d (%d of %d seconds%s) | Healthcheck status: %s", counter, elapsed, limit, note, d.saved["health_check"])
		if replicas > 1 {
			text = replica + " | " + text
		}
		d.line("%s", text)
		if output := lastProbe(d.saved["health_check_logs"]); output != "" {
			d.entry(deployqueue.Entry{Text: output, Sensitive: true})
		}
		status = strings.ReplaceAll(d.savedText("health_check"), `"`, "")
		switch {
		case status == "healthy" && len(pending) > 1:
			pending = pending[1:]
			counter, started = 1, d.Now()
			continue
		case status == "healthy":
			d.markNewVersionHealthy(true)
			d.storeHealthy()
			if replicas > 1 {
				d.line("All %d replicas are healthy.", replicas)
			} else {
				d.line("New container is healthy.")
			}
			break poll
		case status == "unhealthy":
			d.markNewVersionHealthy(false)
			if replicas > 1 {
				d.warn("%s is unhealthy.", replica)
			} else {
				d.warn("New container is unhealthy.")
			}
			d.queryLogs(pending[0])
			break poll
		}
		remaining := float64(limit) - d.Now().Sub(started).Seconds()
		// Each round sleeps at least one second, so the counter also ends the wait when the clock does not move.
		if remaining <= 0 || counter > limit {
			break
		}
		counter++
		d.sleep(min(interval, int64(math.Ceil(remaining))))
	}
	if status == "starting" {
		d.queryLogs(pending[0])
	}
}

// lastProbe describes the last probe in .State.Health.Log, "" without one.
func lastProbe(logs string) string {
	const noOutput, noCode = "(no logs)", "(no return code)"
	output, code := noOutput, noCode
	if probes, _ := php.DecodeJSON(logs).(*php.Array); probes != nil && probes.Len() > 0 {
		if last, _ := probes.Values()[probes.Len()-1].(*php.Array); last != nil {
			if text := last.Get("Output"); php.Truthy(text) {
				output = php.String(text)
			}
			if value := last.Get("ExitCode"); value != nil {
				code = php.String(value)
			}
		}
	}
	if output == noOutput && code == noCode {
		return ""
	}
	return "Healthcheck logs: " + output + " | Return code: " + code
}

func (d *deployment) storeHealthy() {
	const healthy = "running:healthy"
	d.tx(func(u *apiwrite.Unit) error {
		if d.isAdditionalServer {
			_, err := u.Tx.ExecContext(u.Ctx, "UPDATE additional_destinations SET status=$3 WHERE application_id=$1 AND server_id=$2", d.application.ID(), d.server.ID, healthy)
			return err
		}
		if err := d.application.Set("status", healthy); err != nil {
			return err
		}
		return u.Save(d.application)
	})
}
