package composestore

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/remote"
)

var errNoServer = errors.New("the resource has no server")

var caddyImage = regexp.MustCompile(`(?:^|/)caddy-docker-proxy:(\d+)\.(\d+)`)

// LoadServer reads the settings of a server for the parser.
func LoadServer(u *apiwrite.Unit, id int64) (*compose.Server, error) {
	server, err := remote.LoadServer(u.Ctx, u.Tx, id)
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, errNoServer
	}
	if err != nil {
		return nil, err
	}
	rows, err := u.List("server_setting", "id", "id=$1", server.Settings.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errNoServer
	}
	settings := rows[0]
	var raw []byte
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT proxy FROM servers WHERE id=$1", id).Scan(&raw); err != nil {
		return nil, err
	}
	proxy, _ := php.DecodeJSON(string(raw)).(*php.Array)
	if proxy == nil {
		proxy = php.NewArray()
	}
	fallback, err := fallbackDomain(u, server)
	if err != nil {
		return nil, err
	}
	kind, _ := proxy.Get("type").(string)
	s := &compose.Server{
		IP: server.IP, WildcardDomain: settings.Text("wildcard_domain"), FallbackDomain: fallback, ProxyType: kind,
		ExactLabels: flag(settings, "generate_exact_labels"), TrafficAnalytics: flag(settings, "is_traffic_analytics_enabled"),
		CaddyLogAppend: caddySupportsLogAppend(proxy, kind),
	}
	if resolver := settings.Text("traefik_certificate_resolver"); !php.Blank(resolver) && resolver != "none" {
		s.CertificateResolver = resolver
	}
	if drain := settings.Raw("logdrain_type"); drain != nil {
		s.LogDrain = logDrain(settings, String(drain))
	}
	if isDevelopment() && server.IP == "coolify-testing-host" {
		s.HostPaths = []compose.HostPath{
			{Container: "/data/coolify/backups", Host: developmentVolume("DEV_COOLIFY_BACKUPS_VOLUME", "coolify_dev_backups_data")},
			{Container: "/data/coolify", Host: developmentVolume("DEV_COOLIFY_DATA_VOLUME", "coolify_dev_coolify_data")},
		}
	}
	return s, nil
}

var volumeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// developmentVolume is devDockerVolumeDataPath(): the testing host uses the Docker daemon of the development machine.
func developmentVolume(variable, fallback string) string {
	name := os.Getenv(variable)
	if !volumeName.MatchString(name) {
		name = fallback
	}
	return "/var/lib/docker/volumes/" + name + "/_data"
}

func caddySupportsLogAppend(proxy *php.Array, kind string) bool {
	major, _ := CaddyVersion(proxy, kind)
	return major > 0
}

// CaddyVersion is the version of caddy-docker-proxy that Server::caddyRunsCurrentVersion()
// accepts (2.9 or newer), and 0 for an older or unknown version.
func CaddyVersion(proxy *php.Array, kind string) (major, minor int) {
	if kind != "CADDY" {
		return 0, 0
	}
	if proxy.Get("status") == "running" {
		saved, applied := proxy.Get("last_saved_settings"), proxy.Get("last_applied_settings")
		if php.Truthy(proxy.Get("certificates_restart_required")) || !php.Blank(saved) && !php.Blank(applied) && !php.Identical(saved, applied) {
			return 0, 0
		}
	}
	document, err := compose.ParseDocument(php.String(proxy.Get("last_saved_proxy_configuration")))
	if err != nil {
		return 0, 0
	}
	for _, key := range []string{"services", "caddy", "image"} {
		values, _ := document.(*php.Array)
		if values == nil {
			return 0, 0
		}
		document = values.Get(key)
	}
	image, _ := document.(string)
	version := caddyImage.FindStringSubmatch(image)
	if version == nil {
		return 0, 0
	}
	major, _ = strconv.Atoi(version[1])
	minor, _ = strconv.Atoi(version[2])
	if major < 2 || major == 2 && minor < 9 {
		return 0, 0
	}
	return major, minor
}

// logDrain is generate_log_drain_configuration().
func logDrain(settings *apiwrite.Record, kind string) *php.Array {
	if kind != "cloudwatch" {
		return php.Map("driver", "fluentd", "options", php.Map(
			"fluentd-address", "tcp://127.0.0.1:24224",
			"fluentd-async", "true",
			"fluentd-sub-second-precision", "true",
			"env", "COOLIFY_APP_NAME,COOLIFY_PROJECT_NAME,COOLIFY_SERVER_IP,COOLIFY_ENVIRONMENT_NAME",
			"labels", "coolify.projectName,coolify.environmentName,coolify.resourceName,coolify.serviceName",
		))
	}
	config, _ := settings.Get("logdrain_config").(*apiwrite.Map)
	value := func(key string) any {
		if config == nil {
			return nil
		}
		drain, _ := config.Get(kind).(*apiwrite.Map)
		if drain == nil {
			return nil
		}
		return drain.Get(key)
	}
	options := php.Map(
		"awslogs-region", value("region"),
		"awslogs-group", value("group"),
		"awslogs-create-group", "true",
		"mode", "non-blocking",
		"tag", String(value("stream_prefix"))+"{{.Name}}",
	)
	return php.Map("driver", "awslogs", "options", options.Filter(func(_, value any) bool { return !php.Blank(value) }))
}

// fallbackDomain is sslip().
func fallbackDomain(u *apiwrite.Unit, server *remote.Server) (string, error) {
	if isDevelopment() && server.ID == 0 {
		return "http://127.0.0.1.sslip.io", nil
	}
	ip := server.IP
	if ip == "host.docker.internal" {
		ip = "localhost"
		if !isDevelopment() {
			settings, err := u.List("instance_settings", "id", "id=0")
			if err != nil {
				return "", err
			}
			for _, field := range []string{"public_ipv6", "public_ipv4"} {
				if len(settings) > 0 && apiwrite.Bool(settings[0].Raw(field)) {
					ip = settings[0].Text(field)
				}
			}
		}
	}
	return "http://" + sslipLabel(resolveHost(u.Ctx, ip)) + ".sslip.io", nil
}

func resolveHost(ctx context.Context, host string) string {
	if _, err := netip.ParseAddr(remote.NormalizeIP(host)); err == nil {
		return host
	}
	for _, network := range []string{"ip4", "ip6"} {
		if found, err := net.DefaultResolver.LookupNetIP(ctx, network, host); err == nil && len(found) > 0 {
			return found[0].Unmap().String()
		}
	}
	return host
}

func sslipLabel(ip string) string {
	ip = remote.NormalizeIP(ip)
	if address, err := netip.ParseAddr(ip); err != nil || !address.Is6() {
		return ip
	}
	if strings.HasPrefix(ip, "::") {
		ip = "0" + ip
	}
	if strings.HasSuffix(ip, "::") {
		ip += "0"
	}
	return strings.ReplaceAll(ip, ":", "-")
}
