package clustermove

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/internal/dns"
	"app/internal/nodedns"
	"app/internal/nodenetwork"
	"app/models"
)

// Domain DNS statuses of decision 0019 (App\Enums\DomainDnsStatus).
const (
	DNSAutomatic    = "automatic"
	DNSNotConnected = "not_connected"
	DNSAutomaticOff = "automatic_off"
	DNSManual       = "manual"
)

// DomainDNS is the DNS status of one hostname for the check of the move form.
type DomainDNS struct {
	Hostname  string
	Status    string
	Label     string
	BadgeType string
	Provider  *string
}

// MissingDNS is a domain of the cluster resource whose DNS record does not point to every ingress address.
type MissingDNS struct {
	Hostname string
	Missing  []string
}

// Route is a public domain of a cluster resource with its container port and indexing option.
type Route struct {
	Scheme  string
	Host    string
	Port    int64
	Path    string
	NoIndex bool
}

// dataRoutes are the routes that clustermovedata needs for certificates and the forward.
func dataRoutes(list []Route) []clustermovedata.Route {
	out := make([]clustermovedata.Route, len(list))
	for i, route := range list {
		out[i] = clustermovedata.Route{Scheme: route.Scheme, Host: route.Host, Path: route.Path}
	}
	return out
}

// isGeneratedDomain tells whether a URL is a sslip.io domain with the IP of the v4 server.
func isGeneratedDomain(server *models.Server, raw string) bool {
	if server == nil {
		return false
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	ip := strings.TrimSpace(server.IP)
	return strings.HasSuffix(host, ".sslip.io") && ip != "" && strings.Contains(host, ip)
}

// urlRoutes maps comma-separated v4 URLs to routes of a cluster resource, without the generated sslip.io
// domains of the v4 server. The container port is the port in the URL, then the port override, then defaultPort.
func urlRoutes(urls string, server *models.Server, defaultPort int, portOverrides map[string]any, noindex []string) []Route {
	excluded := map[string]bool{}
	for _, item := range noindex {
		excluded[strings.ToLower(strings.TrimSpace(item))] = true
	}
	out := []Route{}
	for _, raw := range strings.Split(urls, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" || isGeneratedDomain(server, raw) {
			continue
		}
		full := raw
		if !strings.Contains(full, "://") {
			full = "https://" + full
		}
		parsed, err := url.Parse(full)
		if err != nil {
			continue
		}
		host := strings.ToLower(parsed.Hostname())
		if host == "" {
			continue
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" {
			scheme = "https"
		}
		port := defaultPort
		if parsed.Port() != "" {
			if n, err := strconv.Atoi(parsed.Port()); err == nil && n > 0 {
				port = n
			}
		} else if value, ok := portOverrides[withoutPort(full)]; ok {
			if n, err := strconv.Atoi(apiwrite.String(value)); err == nil && n > 0 {
				port = n
			}
		}
		path := strings.TrimRight(parsed.EscapedPath(), "/")
		if path == "" {
			path = ""
		}
		noIndex := excluded[host] || excluded[strings.ToLower(strings.TrimSpace(raw))]
		out = append(out, Route{Scheme: scheme, Host: host, Port: int64(port), Path: path, NoIndex: noIndex})
	}
	return dedupeRoutes(out)
}

// withoutPort is DomainPortOverrides::withoutPort(): scheme://host[/path] without the port.
func withoutPort(raw string) string {
	full := raw
	if !strings.Contains(full, "://") {
		full = "https://" + full
	}
	parsed, err := url.Parse(full)
	if err != nil {
		return raw
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return raw
	}
	path := strings.TrimRight(parsed.EscapedPath(), "/")
	return scheme + "://" + host + path
}

func dedupeRoutes(list []Route) []Route {
	out := make([]Route, 0, len(list))
	seen := map[string]bool{}
	for _, route := range list {
		key := route.Host + route.Path
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, route)
	}
	return out
}

func overridesOf(rec *apiwrite.Record) map[string]any {
	value := rec.Get("domain_port_overrides")
	return anyMap(value)
}

func noindexOf(rec *apiwrite.Record) []string {
	value := rec.Get("noindex_domains")
	list, _ := value.([]any)
	out := []string{}
	for _, item := range list {
		out = append(out, strings.ToLower(strings.TrimSpace(apiwrite.String(item))))
	}
	if m := anyMap(value); len(m) > 0 && len(out) == 0 {
		for key, value := range m {
			if apiwrite.Bool(value) {
				out = append(out, strings.ToLower(key))
			}
		}
	}
	return out
}

func anyMap(value any) map[string]any {
	out := map[string]any{}
	switch v := value.(type) {
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			out[key] = v.Get(key)
		}
	case map[string]any:
		for key, item := range v {
			out[key] = item
		}
	}
	return out
}

func anyList(value any) []any {
	list, _ := value.([]any)
	if list == nil {
		if l, ok := value.([]string); ok {
			for _, item := range l {
				list = append(list, item)
			}
		}
	}
	return list
}

// clusterIngressAddresses are the public addresses of the ingress Nodes of a cluster.
func clusterIngressAddresses(u *apiwrite.Unit, cluster *models.NodeCluster) ([]string, error) {
	if cluster == nil {
		return []string{}, nil
	}
	return nodedns.ClusterIngressAddresses(u, cluster, cluster.TeamID, true)
}

// sourceHostnames are the v4 domains that move to the cluster, without the generated sslip.io domains.
func sourceHostnames(ctx context.Context, u *apiwrite.Unit, source *apiwrite.Record) ([]string, error) {
	server, err := destinationServer(u, source)
	if err != nil {
		return nil, err
	}
	urls := []string{}
	switch source.Model.Type {
	case "service":
		parts, err := models.List[models.ServiceApplication](u.Ctx, "id", "service_id=$1 AND deleted_at IS NULL", source.ID())
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			if part.FQDN != nil {
				urls = append(urls, *part.FQDN)
			}
		}
	case "application":
		if source.Text("build_pack") == "dockercompose" {
			if domains, ok := decodeComposeDomains(source.Text("docker_compose_domains")); ok {
				for _, value := range domains {
					urls = append(urls, value)
				}
			}
		} else {
			urls = append(urls, source.Text("fqdn"))
		}
	}
	hosts := []string{}
	for _, route := range urlRoutes(strings.Join(nonEmpty(urls), ","), server, 80, nil, nil) {
		if strings.HasSuffix(route.Host, ".sslip.io") {
			continue
		}
		if !containsString(hosts, route.Host) {
			hosts = append(hosts, route.Host)
		}
	}
	return hosts, nil
}

func nonEmpty(list []string) []string {
	out := []string{}
	for _, item := range list {
		if strings.TrimSpace(item) != "" {
			out = append(out, item)
		}
	}
	return out
}

// decodeComposeDomains reads docker_compose_domains: {service: {domain: "..."}} or {service: "..."}.
func decodeComposeDomains(raw string) (map[string]string, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	decoded, err := apiwrite.Decode([]byte(raw))
	if err != nil {
		return nil, false
	}
	out := map[string]string{}
	if m, ok := decoded.(*apiwrite.Map); ok {
		for _, key := range m.Keys() {
			switch value := m.Get(key).(type) {
			case string:
				out[key] = value
			case *apiwrite.Map:
				out[key] = apiwrite.String(value.Get("domain"))
			}
		}
		return out, true
	}
	return nil, false
}

// missingDNS of a completed move: each hostname of the cluster resource with the ingress addresses that its DNS misses.
func missingDNS(u *apiwrite.Unit, move *models.ClusterMove) ([]MissingDNS, error) {
	var workloads []*models.NodeWorkload
	var err error
	if move.NodeStackID != nil {
		workloads, err = models.List[models.NodeWorkload](u.Ctx, "id", "node_stack_id=$1", *move.NodeStackID)
	} else if move.NodeWorkloadID != nil {
		w, e := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", *move.NodeWorkloadID)
		err, workloads = e, []*models.NodeWorkload{}
		if w != nil {
			workloads = append(workloads, w)
		}
	}
	if err != nil {
		return nil, err
	}
	addrs := []string{}
	if move.NodeClusterID != nil {
		cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", *move.NodeClusterID)
		if err != nil {
			return nil, err
		}
		if addrs, err = clusterIngressAddresses(u, cluster); err != nil {
			return nil, err
		}
	}
	out := []MissingDNS{}
	for _, workload := range workloads {
		domains, _ := workload.Domains.Decode().([]any)
		if len(domains) == 0 {
			continue
		}
		hosts := workshopHostnames(workload)
		if len(hosts) == 0 {
			continue
		}
		records, err := models.Select[models.ManagedDnsRecord](u.Ctx, `SELECT r.* FROM managed_dns_records r
 JOIN managed_dns_record_references f ON f.managed_dns_record_id=r.id
 WHERE r.team_id=$1 AND f.resource_type=$2 AND f.resource_id=$3 ORDER BY r.id`, workload.TeamID, `App\Models\NodeWorkload`, workload.ID)
		if err != nil {
			return nil, err
		}
		for _, host := range hosts {
			var missing []string
			for _, address := range addrs {
				found := false
				for _, rec := range records {
					if strings.EqualFold(rec.Name, host) && dns.SameAddress(rec.Content, address) {
						found = true
						break
					}
				}
				if !found {
					missing = append(missing, address)
				}
			}
			if len(missing) > 0 {
				out = append(out, MissingDNS{Hostname: host, Missing: missing})
			}
		}
	}
	return out, nil
}

// workshopHostnames is NodeWorkload::dnsHostnames(): the domains and the www redirect hosts.
func workshopHostnames(workload *models.NodeWorkload) []string {
	hosts := []string{}
	for _, host := range nodenetwork.Hosts(workload) {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if !containsString(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	for from := range nodenetwork.WWWRedirects(workload) {
		from = strings.ToLower(strings.TrimSuffix(from, "."))
		if !containsString(hosts, from) {
			hosts = append(hosts, from)
		}
	}
	return hosts
}
