package clustermovedata

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/models"
)

type idRow struct {
	ID int64 `db:"id"`
}

type serverIDRow struct {
	ServerID *int64 `db:"server_id"`
}

var sourceTables = map[string]string{
	"App\\Models\\Application":          "applications",
	"App\\Models\\Service":              "services",
	"App\\Models\\StandalonePostgresql": "standalone_postgresqls",
	"App\\Models\\StandaloneMysql":      "standalone_mysqls",
	"App\\Models\\StandaloneMariadb":    "standalone_mariadbs",
	"App\\Models\\StandaloneMongodb":    "standalone_mongodbs",
	"App\\Models\\StandaloneRedis":      "standalone_redis",
	"App\\Models\\StandaloneKeydb":      "standalone_keydbs",
	"App\\Models\\StandaloneDragonfly":  "standalone_dragonflies",
	"App\\Models\\StandaloneClickhouse": "standalone_clickhouses",
}

func sourceTable(class string) string { return sourceTables[class] }

func nowOf(s *apiwrite.Service) time.Time {
	if s != nil && s.Clock != nil {
		return s.Clock().UTC()
	}
	return time.Now().UTC()
}

func readCtx(s *apiwrite.Service, ctx context.Context) context.Context {
	if s == nil {
		return ctx
	}
	return s.Context(ctx)
}

func moveByID(ctx context.Context, s *apiwrite.Service, id int64) (*models.ClusterMove, error) {
	return models.First[models.ClusterMove](readCtx(s, ctx), "", "id=$1", id)
}

func appendLogTx(u *apiwrite.Unit, moveID int64, line string) error {
	text := u.Now().Format("15:04:05") + " " + line
	_, err := u.Tx.ExecContext(u.Ctx, `UPDATE cluster_moves SET log = CASE WHEN log IS NULL OR log='' THEN $2 ELSE log || $3 || $2 END, updated_at=$4 WHERE id=$1`,
		moveID, text, "\n", phptime.DateTime(u.Now()))
	return err
}

func updateMove(ctx context.Context, s *apiwrite.Service, moveID int64, columns *apiwrite.Map, logLine string) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		move, err := models.First[models.ClusterMove](u.Ctx, "", "id=$1", moveID)
		if err != nil {
			return err
		}
		if move == nil {
			return errors.New("the cluster move no longer exists")
		}
		if columns == nil {
			columns = apiwrite.M()
		}
		if err := models.UpdateQuietly(u.Ctx, move, columns); err != nil {
			return err
		}
		if logLine != "" {
			return appendLogTx(u, move.ID, logLine)
		}
		return nil
	})
}

func appendLog(ctx context.Context, s *apiwrite.Service, moveID int64, line string) error {
	return s.InTx(ctx, func(u *apiwrite.Unit) error { return appendLogTx(u, moveID, line) })
}

func sourceExists(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) (bool, error) {
	table := sourceTable(move.SourceType)
	if table == "" {
		return false, nil
	}
	rows, err := models.Select[idRow](readCtx(s, ctx), "SELECT id FROM "+table+" WHERE id=$1 AND deleted_at IS NULL", move.SourceID)
	return len(rows) > 0, err
}

func sourceServer(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) (*models.Server, error) {
	table := sourceTable(move.SourceType)
	if table == "" {
		return nil, nil
	}
	columns := "COALESCE(d.server_id,w.server_id)"
	if table == "services" {
		columns = "COALESCE(d.server_id,w.server_id,r.server_id)"
	}
	rows, err := models.Select[serverIDRow](readCtx(s, ctx), `SELECT `+columns+` AS server_id FROM `+table+` r
 LEFT JOIN standalone_dockers d ON r.destination_type='App\Models\StandaloneDocker' AND d.id=r.destination_id
 LEFT JOIN swarm_dockers w ON r.destination_type='App\Models\SwarmDocker' AND w.id=r.destination_id
 WHERE r.id=$1`, move.SourceID)
	if err != nil || len(rows) == 0 || rows[0].ServerID == nil {
		return nil, err
	}
	server, err := models.First[models.Server](readCtx(s, ctx), "", "id=$1", *rows[0].ServerID)
	if err != nil || server == nil {
		return nil, err
	}
	return server, nil
}

func clusterOf(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) (*models.NodeCluster, error) {
	if move.NodeClusterID == nil {
		return nil, nil
	}
	return models.First[models.NodeCluster](readCtx(s, ctx), "", "id=$1", *move.NodeClusterID)
}

func workloadsOf(ctx context.Context, s *apiwrite.Service, move *models.ClusterMove) ([]*models.NodeWorkload, error) {
	if move.NodeStackID != nil {
		return models.List[models.NodeWorkload](readCtx(s, ctx), "id", "team_id=$1 AND node_stack_id=$2", move.TeamID, *move.NodeStackID)
	}
	if move.NodeWorkloadID == nil {
		return nil, nil
	}
	return models.List[models.NodeWorkload](readCtx(s, ctx), "id", "team_id=$1 AND id=$2", move.TeamID, *move.NodeWorkloadID)
}

func validForwardPath(path string) bool {
	if path == "" {
		return true
	}
	if len(path) > 255 {
		return false
	}
	for _, part := range strings.Split(path[1:], "/") {
		if part == "" {
			return false
		}
		for _, char := range part {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("._~-", char)) {
				return false
			}
		}
	}
	return strings.HasPrefix(path, "/")
}

func routesOfWorkloads(workloads []*models.NodeWorkload) []Route {
	list := []Route{}
	seen := map[string]bool{}
	for _, workload := range workloads {
		for _, route := range nodenetworkRoutes(workload) {
			host := strings.ToLower(route.host)
			path := strings.TrimRight(route.path, "/")
			if !validHost(host) || !validForwardPath(path) {
				continue
			}
			key := host + path
			if seen[key] {
				continue
			}
			seen[key] = true
			scheme := "https"
			if route.scheme == "http" {
				scheme = "http"
			}
			list = append(list, Route{Scheme: scheme, Host: host, Path: path})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Host+list[i].Path < list[j].Host+list[j].Path })
	return list
}

// rawRoute is the stored route of a workload before the filters of the forward.
type rawRoute struct{ scheme, host, path string }

func nodenetworkRoutes(workload *models.NodeWorkload) []rawRoute {
	stored, _ := workload.DomainRoutes.Decode().([]any)
	out := []rawRoute{}
	for _, item := range stored {
		route, ok := item.(*apiwrite.Map)
		if !ok || route == nil {
			continue
		}
		scheme := "https"
		if apiwrite.String(route.Get("scheme")) == "http" {
			scheme = "http"
		}
		out = append(out, rawRoute{scheme: scheme, host: apiwrite.String(route.Get("host")), path: apiwrite.String(route.Get("path"))})
	}
	return out
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	if _, ok := normalizedIP(host); ok {
		return false
	}
	labels := strings.Split(host, ".")
	last := labels[len(labels)-1]
	if last != "" && !strings.ContainsAny(last, "abcdefghijklmnopqrstuvwxyz-") {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, char := range label {
			if !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '-') {
				return false
			}
		}
	}
	return true
}

func hostsOfWorkloads(workloads []*models.NodeWorkload) []string {
	list := []string{}
	seen := map[string]bool{}
	for _, workload := range workloads {
		for _, route := range nodenetworkRoutes(workload) {
			if route.scheme == "http" || !validHost(route.host) || seen[route.host] {
				continue
			}
			seen[route.host] = true
			list = append(list, route.host)
		}
	}
	sort.Strings(list)
	return list
}

func uniqueHosts(routes []Route) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, route := range routes {
		if !seen[route.Host] {
			seen[route.Host] = true
			out = append(out, route.Host)
		}
	}
	return out
}

func normalizedIP(value string) (string, bool) {
	value = apiwrite.NormalizeIPAddress(value)
	address, err := netip.ParseAddr(value)
	if err != nil || address.Zone() != "" {
		return "", false
	}
	return address.String(), true
}

func ingressAddresses(ctx context.Context, s *apiwrite.Service, clusterID int64) ([]string, error) {
	nodes, err := models.List[models.Node](readCtx(s, ctx), "id", "node_cluster_id=$1 AND is_ingress", clusterID)
	if err != nil {
		return nil, err
	}
	list := []string{}
	for _, node := range nodes {
		if address, ok := normalizedIP(node.IP); ok && !slices.Contains(list, address) {
			list = append(list, address)
		}
	}
	return list, nil
}

func customResolvers(ctx context.Context, s *apiwrite.Service) ([]string, error) {
	servers, err := models.Value[models.InstanceSettings, *string](readCtx(s, ctx), "custom_dns_servers", "id=0")
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	list := []string{}
	for _, server := range strings.Split(phpvalue.OrEmpty(servers), ",") {
		if trimmed := strings.TrimSpace(server); trimmed != "" && trimmed != "0" {
			list = append(list, trimmed)
		}
	}
	if len(list) == 0 {
		list = []string{"1.1.1.1"}
	}
	return list, nil
}

func lookupResolver(ctx context.Context, server, host string) ([]string, bool) {
	trimmed := strings.Trim(server, "[]")
	address := net.JoinHostPort(trimmed, "53")
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := resolver.LookupNetIP(callCtx, "ip", host+".")
	if err != nil {
		return nil, false
	}
	list := []string{}
	for _, address := range found {
		address = address.Unmap()
		if address.Zone() != "" {
			continue
		}
		text := address.String()
		if !slices.Contains(list, text) {
			list = append(list, text)
		}
	}
	if len(list) == 0 {
		return nil, false
	}
	return list, true
}

func resolvesOnlyTo(ctx context.Context, resolvers []string, host string, addresses []string) bool {
	for _, resolver := range resolvers {
		found, ok := lookupResolver(ctx, resolver, host)
		if !ok {
			return false
		}
		for _, address := range found {
			if !slices.Contains(addresses, address) {
				return false
			}
		}
	}
	return true
}

func refusal(cluster *models.NodeCluster, server *models.Server, proxyType string) string {
	switch {
	case server.TeamID != cluster.TeamID:
		return "the v4 server is not in the team of the cluster."
	case server.IsTransferredAway():
		return "the v4 server was transferred to another instance."
	case proxyType != "TRAEFIK" && proxyType != "CADDY":
		return "the v4 server has no Coolify proxy."
	}
	return ""
}

func forwardFile(move *models.ClusterMove, kind string) string {
	extension := "yaml"
	if kind == "CADDY" {
		extension = "caddy"
	}
	return strings.TrimRight(proxy.Path(kind), "/") + "/dynamic/coolify-move-" + move.UUID + "." + extension
}

func traefikConfig(move *models.ClusterMove, routes []Route, nodes []string) string {
	prefix := "coolify-move-" + move.UUID
	redirect := prefix + "-redirect-to-https"
	retry := prefix + "-retry"
	routers, services, middlewares, transports := php.NewArray(), php.NewArray(), php.NewArray(), php.NewArray()
	for index, route := range routes {
		name := prefix + "-" + strconv.Itoa(index)
		rule := "Host(`" + route.Host + "`)"
		if route.Path != "" {
			rule += " && (Path(`" + route.Path + "`) || PathPrefix(`" + route.Path + "/`))"
		}
		https := route.Scheme == "https"
		servers := php.NewArray()
		for _, node := range nodes {
			scheme := "http://"
			if https {
				scheme = "https://"
			}
			servers.Append(php.Map("url", scheme+apiwrite.HostForURL(node)))
		}
		services.Set(name, php.Map("loadBalancer", php.Map(
			"servers", servers,
			"passHostHeader", true,
			"passiveHealthCheck", php.Map("failureWindow", "60s", "maxFailedAttempts", 1),
			"serversTransport", name,
		)))
		transport := php.NewArray()
		if https {
			transport.Set("serverName", route.Host)
		}
		transport.Set("forwardingTimeouts", php.Map("dialTimeout", "3s"))
		transports.Set(name, transport)
		middlewares.Set(retry, php.Map("retry", php.Map("attempts", 2)))
		if https {
			routers.Set(name, php.Map("entryPoints", php.Strings("https"), "rule", rule, "priority", TraefikPriority,
				"service", name, "middlewares", php.Strings(retry), "tls", php.Map("certResolver", "letsencrypt")))
			routers.Set(name+"-http", php.Map("entryPoints", php.Strings("http"), "rule", rule, "priority", TraefikPriority,
				"service", name, "middlewares", php.Strings(redirect)))
			middlewares.Set(redirect, php.Map("redirectScheme", php.Map("scheme", "https")))
		} else {
			routers.Set(name+"-http", php.Map("entryPoints", php.Strings("http"), "rule", rule, "priority", TraefikPriority,
				"service", name, "middlewares", php.Strings(retry)))
		}
	}
	http := php.NewArray()
	if routers.Len() > 0 {
		http.Set("routers", routers)
	}
	if services.Len() > 0 {
		http.Set("services", services)
	}
	if middlewares.Len() > 0 {
		http.Set("middlewares", middlewares)
	}
	if transports.Len() > 0 {
		http.Set("serversTransports", transports)
	}
	config := php.NewArray()
	if http.Len() > 0 {
		config.Set("http", http)
	}
	return "# Coolify: forward of a resource that moved to a cluster. Coolify removes this file.\n" + yaml.Dump(config, yaml.Options{Inline: 10, Indent: 2})
}

func caddyConfig(routes []Route, nodes []string) string {
	type groupKey struct{ scheme, host string }
	order := []groupKey{}
	groups := map[groupKey][]Route{}
	for _, route := range routes {
		key := groupKey{route.Scheme, route.Host}
		if _, found := groups[key]; !found {
			order = append(order, key)
		}
		groups[key] = append(groups[key], route)
	}
	blocks := []string{}
	for _, key := range order {
		https := key.scheme == "https"
		upstreams := make([]string, len(nodes))
		for i, node := range nodes {
			scheme := "http://"
			if https {
				scheme = "https://"
			}
			upstreams[i] = scheme + apiwrite.HostForURL(node)
		}
		proxy := []string{
			"\t\treverse_proxy " + strings.Join(upstreams, " ") + " {",
			"\t\t\theader_up Host " + key.host,
			"\t\t\tlb_try_duration 5s",
			"\t\t\tfail_duration 10s",
		}
		if https {
			proxy = append(proxy, "\t\t\ttransport http {", "\t\t\t\ttls_server_name "+key.host, "\t\t\t}")
		}
		proxy = append(proxy, "\t\t}")
		list := append([]Route(nil), groups[key]...)
		sort.SliceStable(list, func(i, j int) bool { return len(list[i].Path) > len(list[j].Path) })
		lines := []string{key.scheme + "://" + key.host + " {"}
		for index, route := range list {
			if route.Path == "" {
				lines = append(lines, "\thandle {")
			} else {
				lines = append(lines, "\t@path"+strconv.Itoa(index)+" path "+route.Path+" "+route.Path+"/*", "\thandle @path"+strconv.Itoa(index)+" {")
			}
			lines = append(lines, proxy...)
			lines = append(lines, "\t}")
		}
		lines = append(lines, "}")
		blocks = append(blocks, strings.Join(lines, "\n"))
	}
	return "# Coolify: forward of a resource that moved to a cluster. Coolify removes this file.\n" + strings.Join(blocks, "\n\n") + "\n"
}
