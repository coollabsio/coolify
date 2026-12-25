package ops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/sentinelreport"
	"app/internal/serverstate"
)

func init() {
	live.Register("CheckAndStartSentinelJob", checkSentinel, live.Options{Timeout: 2 * time.Minute, Unique: &live.Unique{
		For: 10 * time.Minute,
		ID: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
			_, server, err := load(ctx, d, raw)
			if err != nil {
				return "", err
			}
			return server.UUID, nil
		},
	}})
	live.RegisterAction(`Server\StartSentinel`, startSentinelAction)
	live.RegisterAction(`Server\StopSentinel`, stopSentinel)
}

const (
	sentinelStatusCommand = "timeout -k 5s 20s docker ps -a --filter 'name=^coolify-sentinel$' --format '{{.State}} {{.Status}}'"

	// One SSH call reads the version and the last push result. An old Sentinel has no push result, and `|| true` keeps
	// its exit code 0. printf is a shell builtin, so the token is not a process argument.
	sentinelVersionCommand = `timeout -k 5s 20s docker exec coolify-sentinel sh -c 'curl -s --max-time 5 http://127.0.0.1:8888/api/version; echo; ` +
		`printf "Authorization: Bearer %s\n" "$TOKEN" | curl -sf --max-time 5 -H @- http://127.0.0.1:8888/api/push-status || true'`
)

// checkSentinel starts a Sentinel that is missing, stopped, unhealthy, outdated or silent.
func checkSentinel(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	env, server, err := load(ctx, d, raw)
	if err != nil || !server.SentinelEnabled() || !env.Functional(server) {
		return err
	}
	latest, err := sentinelreport.LatestVersion(ctx, env)
	if err != nil {
		return err
	}
	start := func() error {
		return startSentinel(ctx, d, env, server.ID, sentinelStart{Restart: true, LatestVersion: &latest})
	}
	// An SSH failure stops the job, so it is never mistaken for a missing container.
	status, err := d.Remote.Run(ctx, server.Server, []string{sentinelStatusCommand}, remote.Opts{Short: true})
	if err != nil {
		return err
	}
	if !strings.HasPrefix(phpvalue.Trim(status.Text), "running") {
		return start()
	}
	if strings.Contains(status.Text, "(unhealthy)") {
		if err := sentinelreport.RememberProblem(ctx, env, server.ID, "The Sentinel container was unhealthy. Coolify restarted it."); err != nil {
			return err
		}
		return start()
	}
	output, err := d.Remote.Run(ctx, server.Server, []string{sentinelVersionCommand}, remote.Opts{Short: true, IgnoreErrors: true})
	if err != nil {
		return err
	}
	running, pushStatus, _ := strings.Cut(phpvalue.Trim(output.Text), "\n")
	if err := rememberPushError(ctx, env, server.ID, pushStatus); err != nil {
		return err
	}
	// Without a version the API does not answer yet. When it stays down, the health check fails.
	if !apiwrite.Blank(running) && phpvalue.CompareVersions(phpvalue.Trim(running), latest) < 0 {
		return start()
	}
	lastSign := server.SentinelUpdated
	if server.SentinelWaiting.Valid {
		lastSign = server.SentinelWaiting.Time
	}
	if !lastSign.Before(env.Now().Add(-max(10*time.Minute, server.SentinelWait()))) {
		return nil
	}
	// A firewall problem stays after a restart, so a silent Sentinel is started once an hour.
	added, err := env.Cache.Add(ctx, "sentinel:stall-restart:"+strconv.FormatInt(server.ID, 10), "1", time.Hour)
	if err != nil || !added {
		return err
	}
	return start()
}

func rememberPushError(ctx context.Context, env *serverstate.Env, server int64, status string) error {
	decoded, _ := apiwrite.Decode([]byte(phpvalue.Trim(status)))
	report, _ := decoded.(*apiwrite.Map)
	if report == nil || apiwrite.Int(report.Get("consecutive_failures")) < 1 || apiwrite.Blank(report.Get("last_error")) {
		return nil
	}
	return sentinelreport.RememberProblem(ctx, env, server, "Sentinel cannot push to Coolify: "+apiwrite.String(report.Get("last_error")))
}

type sentinelStart struct {
	Restart       bool
	LatestVersion *string
	CustomImage   *string // Only a development instance uses it.
}

func startSentinelAction(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var options sentinelStart
	if err := json.Unmarshal(raw, &options); err != nil {
		return err
	}
	env, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	return startSentinel(ctx, d, env, server.ID, options)
}

// withSentinel waits for a running start of the same server: two starts would both remove the container and then use
// the same name. The wait is shorter than the time limit of the check.
func withSentinel(ctx context.Context, d *live.Deps, uuid string, run func(u *apiwrite.Unit) error) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		return u.Block("sentinel-start:"+uuid, 5*time.Minute, 90*time.Second, func() error { return run(u) })
	})
}

func stopSentinel(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	_, server, err := load(ctx, d, raw)
	if err != nil {
		return err
	}
	return withSentinel(ctx, d, server.UUID, func(u *apiwrite.Unit) error { return removeSentinel(ctx, d, u, server) })
}

func removeSentinel(ctx context.Context, d *live.Deps, u *apiwrite.Unit, server *serverstate.Server) error {
	if _, err := d.Remote.Run(ctx, server.Server, []string{"docker rm -f coolify-sentinel"}, remote.Opts{IgnoreErrors: true}); err != nil {
		return err
	}
	return changeServer(u, server.ID, func(rec *apiwrite.Record) error { return rec.Set("sentinel_updated_at", neverReported(u)) })
}

// neverReported is the time of sentinelHeartbeat(isReset: true).
func neverReported(u *apiwrite.Unit) time.Time { return u.Now().Add(-6000 * time.Minute) }

// changeServer commits, so that the row is not locked during the next SSH command.
func changeServer(u *apiwrite.Unit, id int64, change func(rec *apiwrite.Record) error) error {
	records, err := u.ListTrashed("server", "id", "id=$1", id)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return live.ErrMissingModel
	}
	if err := change(records[0]); err != nil {
		return err
	}
	if err := u.Save(records[0]); err != nil {
		return err
	}
	return u.Commit()
}

// StartSentinel is StartSentinel::run($server, $restart): a page starts Sentinel in its request.
func StartSentinel(ctx context.Context, d *live.Deps, env *serverstate.Env, server int64, restart bool) error {
	return startSentinel(ctx, d, env, server, sentinelStart{Restart: restart})
}

// startSentinel replaces the Sentinel container with one that has the current settings.
func startSentinel(ctx context.Context, d *live.Deps, env *serverstate.Env, id int64, options sentinelStart) error {
	server, err := serverstate.Load(ctx, d.DB, id)
	if err != nil || !server.SentinelEnabled() {
		return err
	}
	return withSentinel(ctx, d, server.UUID, func(u *apiwrite.Unit) error {
		// The settings can change during the wait for the lock.
		server, err := serverstate.Load(ctx, d.DB, id)
		if err != nil || !server.SentinelEnabled() {
			return err
		}
		if options.Restart {
			if err := removeSentinel(ctx, d, u, server); err != nil {
				return err
			}
		}
		version := ""
		if options.LatestVersion != nil {
			version = *options.LatestVersion
		} else if version, err = sentinelreport.LatestVersion(ctx, env); err != nil {
			return err
		}
		commands, err := sentinelCommands(ctx, u, env, server, version, options.CustomImage)
		if err != nil {
			return err
		}
		err = changeServer(u, id, func(rec *apiwrite.Record) error {
			return errors.Join(rec.Set("sentinel_updated_at", neverReported(u)), rec.Set("sentinel_waiting_since", u.Now()))
		})
		if err != nil {
			return err
		}
		if _, err := d.Remote.Run(ctx, server.Server, commands, remote.Opts{}); err != nil {
			return err
		}
		settings, err := sentinelSettings(u, server)
		if err != nil {
			return err
		}
		if err := settings.Set("is_sentinel_enabled", true); err != nil {
			return err
		}
		if err := u.Save(settings); err != nil {
			return err
		}
		if err := u.Commit(); err != nil {
			return err
		}
		// A report that arrived in the meantime ends the waiting.
		err = changeServer(u, id, func(rec *apiwrite.Record) error {
			if rec.Raw("sentinel_waiting_since") == nil {
				return nil
			}
			return rec.Set("sentinel_waiting_since", u.Now())
		})
		if err != nil {
			return err
		}
		model := handoff.Model("Server", id)
		u.Dispatch(handoff.Job{Class: `App\Events\SentinelRestarted`, Args: handoff.Args{"server": model, "version": version}})
		if !apiwrite.Bool(settings.Get("is_sentinel_pull_enabled")) {
			return nil
		}
		// The first pull does not wait for the schedule, and the pull interval starts now.
		spacing := time.Duration(max(60, apiwrite.Int(settings.Get("sentinel_push_interval_seconds")))-10) * time.Second
		if err := env.Cache.Put(ctx, "sentinel:pull-due:"+strconv.FormatInt(id, 10), "1", spacing); err != nil {
			return err
		}
		u.Dispatch(handoff.Job{Class: `App\Jobs\PullSentinelReportJob`, Args: handoff.Args{"server": model}, Delay: 10 * time.Second})
		return nil
	})
}

func sentinelSettings(u *apiwrite.Unit, server *serverstate.Server) (*apiwrite.Record, error) {
	settings, err := u.Load("server_setting", "id=$1", server.Settings.ID)
	if err == nil && settings == nil {
		err = errors.New("the server has no settings")
	}
	return settings, err
}

// sentinelAddress is ensureSentinelUrl(): it saves an address for a server without one.
func sentinelAddress(u *apiwrite.Unit, server *serverstate.Server, settings *apiwrite.Record) (string, error) {
	address := settings.Text("sentinel_custom_url")
	local := server.ID == 0 || server.IP == "host.docker.internal"
	// The local Sentinel uses the coolify network, because a firewall of the host can refuse the host gateway.
	if parsed, err := url.Parse(address); local && err == nil && strings.EqualFold(parsed.Hostname(), "host.docker.internal") {
		address = ""
	}
	if !apiwrite.Blank(address) {
		return address, nil
	}
	records, err := u.ListTrashed("server", "id", "id=$1", server.ID)
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "", live.ErrMissingModel
	}
	generated, err := u.SentinelURL(records[0])
	if err != nil {
		return "", err
	}
	if err := settings.Set("sentinel_custom_url", generated); err != nil {
		return "", err
	}
	if err := u.SaveQuietly(settings); err != nil {
		return "", err
	}
	return apiwrite.String(generated), u.Commit()
}

// sentinelCA is a PEM file with the CA of an instance that has a private certificate. Sentinel then trusts it for its
// pushes.
const sentinelCA = "push-endpoint-ca.pem"

func sentinelCommands(ctx context.Context, u *apiwrite.Unit, env *serverstate.Env, server *serverstate.Server, version string, customImage *string) ([]string, error) {
	token, err := env.SentinelToken(ctx, server)
	if err != nil {
		return nil, err
	}
	settings, err := sentinelSettings(u, server)
	if err != nil {
		return nil, err
	}
	address, err := sentinelAddress(u, server, settings)
	if err != nil {
		return nil, err
	}
	on := func(field string) bool { return apiwrite.Bool(settings.Get(field)) }
	analytics := on("is_traffic_analytics_enabled")
	hasProxyLog := server.ProxyType() == proxy.Traefik || server.ProxyType() == proxy.Caddy
	logs := dockerconf.DevHostPath(server.IP, strings.TrimRight(proxy.Path(server.ProxyType()), "/"))

	environment, err := sentinelEnvironment(settings, token, address, analytics && hasProxyLog, logs+"/access.log")
	if err != nil {
		return nil, err
	}
	registry, err := u.List("instance_settings", "id", "id=0")
	if err != nil {
		return nil, err
	}
	image := "docker.io"
	if len(registry) > 0 && registry[0].Text("docker_registry_url") != "" && registry[0].Text("docker_registry_url") != "0" {
		image = registry[0].Text("docker_registry_url")
	}
	image += "/coollabsio/sentinel:" + version
	if dockerconf.Dev() && customImage != nil && *customImage != "" && *customImage != "0" {
		image = *customImage
	}
	// The reads above must not hold a lock during the SSH commands.
	if err := u.Commit(); err != nil {
		return nil, err
	}

	files, file := dockerconf.DevHostPath(server.IP, proxy.BasePath()+"/sentinel"), dockerconf.DevHostPath(server.IP, proxy.BasePath()+"/sentinel.env")
	network, mount := "", ""
	if server.ID == 0 || server.IP == "host.docker.internal" {
		network = " --network coolify"
	}
	if analytics && hasProxyLog {
		mount = "-v " + remote.Quote(logs+":"+logs+":ro") + " "
	}
	// A daemon with userns-remap refuses --pid host without --userns host.
	run := "docker run -d" + network + " --env-file " + file + " --name coolify-sentinel --restart unless-stopped -v /var/run/docker.sock:/var/run/docker.sock -v " + files + ":/app/db " + mount +
		`--userns host --pid host --health-cmd "curl --fail http://127.0.0.1:8888/api/health || exit 1" --health-start-period 120s --health-interval 10s --health-retries 3 --add-host=host.docker.internal:host-gateway --label coolify.managed=true ` + image

	commands := []string{"docker rm -f coolify-sentinel || true", "mkdir -p " + files}
	if !on("is_container_log_archive_enabled") {
		// Sentinel does not remove its archive when the archive is off.
		commands = append(commands, "rm -rf "+remote.Quote(files+"/container-logs"))
	}
	if analytics && hasProxyLog && !server.IsSwarm() && !server.IsBuild() {
		// Sentinel opens the access log only once, at its start.
		commands = append(commands, "mkdir -p "+remote.Quote(logs), "touch "+remote.Quote(logs+"/access.log"))
	}
	return append(commands,
		"sh -ec "+remote.Quote(strings.Join([]string{
			"trap " + remote.Quote("rm -f "+file) + " EXIT",
			// The mode is set before the token is written, so it does not depend on the umask of the server.
			"rm -f " + file,
			"touch " + file,
			"chmod 600 " + file,
			"echo '" + base64.StdEncoding.EncodeToString([]byte(environment)) + "' | base64 -d | tee " + file + " > /dev/null",
			"if [ -f " + remote.Quote(files+"/"+sentinelCA) + " ]; then echo " + remote.Quote("PUSH_ENDPOINT_CA_PATH=/app/db/"+sentinelCA) + " >> " + file + "; fi",
			run,
			"rm -f " + file,
			"trap - EXIT",
		}, "\n")),
		"chown -R 9999:root "+files,
		"chmod -R 700 "+files,
	), nil
}

// sentinelEnvironment is the content of the env file. Docker reads it line by line, so a line break in a value would
// add a variable.
func sentinelEnvironment(settings *apiwrite.Record, token, address string, traffic bool, accessLog string) (string, error) {
	var content strings.Builder
	var err error
	add := func(name, value string) {
		if err == nil && strings.ContainsAny(value, "\r\n") {
			err = fmt.Errorf("The Sentinel setting %s must not contain a line break.", name)
		}
		content.WriteString(name + "=" + value + "\n")
	}
	flag := func(field string) string { return strconv.FormatBool(apiwrite.Bool(settings.Get(field))) }
	text := func(field string) string { return apiwrite.String(settings.Get(field)) }
	or := func(field, fallback string) string {
		if value := text(field); value != "" && value != "0" {
			return value
		}
		return fallback
	}

	add("TOKEN", token)
	add("DEBUG", flag("is_sentinel_debug_enabled"))
	pull := apiwrite.Bool(settings.Get("is_sentinel_pull_enabled"))
	if pull {
		// Coolify reads the report over SSH. An old Sentinel stops without an address, also when it does not push.
		add("PUSH_ENABLED", "false")
	}
	if !apiwrite.Blank(address) {
		add("PUSH_ENDPOINT", address)
	} else if !pull {
		return "", errors.New("Set an instance FQDN, public IP, or reachable Coolify URL before enabling Sentinel.")
	}
	add("PUSH_INTERVAL_SECONDS", text("sentinel_push_interval_seconds"))
	add("COLLECTOR_ENABLED", flag("is_metrics_enabled"))
	add("COLLECTOR_REFRESH_RATE_SECONDS", text("sentinel_metrics_refresh_rate_seconds"))
	add("COLLECTOR_RETENTION_PERIOD_DAYS", text("sentinel_metrics_history_days"))
	if traffic {
		add("TRAFFIC_ENABLED", "true")
		add("TRAFFIC_PROXY_TYPE", "auto")
		add("TRAFFIC_ACCESS_LOG_PATH", accessLog)
		add("TRAFFIC_TOPN", or("traffic_topn", "50"))
		add("TRAFFIC_SAMPLE_THRESHOLD", or("traffic_sample_threshold", "0"))
		add("TRAFFIC_RETENTION_1H_DAYS", or("traffic_retention_1h_days", "30"))
		add("TRAFFIC_RETENTION_1D_DAYS", or("traffic_retention_1d_days", "395"))
		add("GEOIP_ENABLED", flag("is_geoip_enabled"))
		add("GEOIP_REFRESH_DAYS", or("geoip_refresh_days", "30"))
		add("TRAFFIC_IP_MODE", or("traffic_ip_mode", "full"))
		if license := text("geoip_maxmind_license_key"); apiwrite.Bool(settings.Get("is_geoip_enabled")) && !apiwrite.Blank(license) {
			add("GEOIP_MAXMIND_LICENSE_KEY", license)
		}
	}
	add("LOG_ARCHIVE_ENABLED", flag("is_container_log_archive_enabled"))
	add("LOG_ARCHIVE_MAX_FILE_MB", text("log_archive_max_file_mb"))
	add("LOG_ARCHIVE_MAX_TOTAL_MB", text("log_archive_max_total_mb"))
	add("LOG_ARCHIVE_RETENTION_DAYS", text("log_archive_retention_days"))
	return content.String(), err
}
