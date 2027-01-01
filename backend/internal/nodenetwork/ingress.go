package nodenetwork

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/remote"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"go.laravel.com/crypt"
)

const maxRoutes = 10_000

// Route is a public domain of a workload, as domain_routes has it.
type Route struct {
	Scheme  string // "http" or "https"
	Host    string
	Port    int64  // Of the container.
	Path    string // Empty, or a prefix as "/api".
	NoIndex bool
}

func (r Route) URL() string { return r.Scheme + "://" + r.Host + r.Path }

// Routes are the domains of the workload in their order.
func Routes(workload *models.NodeWorkload) []Route {
	stored, _ := workload.DomainRoutes.Decode().([]any)
	list := []Route{}
	for _, item := range stored {
		if route, ok := item.(*apiwrite.Map); ok && route != nil {
			scheme := "https"
			if apiwrite.String(route.Get("scheme")) == "http" {
				scheme = "http"
			}
			list = append(list, Route{scheme, apiwrite.String(route.Get("host")), apiwrite.Int(route.Get("port")), apiwrite.String(route.Get("path")), apiwrite.Bool(route.Get("noindex"))})
		}
	}
	return list
}

var (
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	routePath = regexp.MustCompile(`^(/[A-Za-z0-9._~!$&()+,;=:@%-]+)+$`)
	digits    = regexp.MustCompile(`^[0-9]+$`)
)

// ValidHost accepts a lowercase host name with a dot that is not an IP address. Sentinel refuses all routes for one wrong host.
func ValidHost(host string) bool {
	labels := strings.Split(host, ".")
	return len(host) <= 253 && len(labels) > 1 && !digits.MatchString(labels[len(labels)-1]) &&
		!slices.ContainsFunc(labels, func(label string) bool { return !hostLabel.MatchString(label) })
}

// ValidPath accepts "" and a path without a slash at the end.
func ValidPath(path string) bool {
	return path == "" || len(path) <= 255 && routePath.MatchString(path)
}

// WWWRedirects are the hosts that only redirect to a domain, with that domain. A domain of the workload is never one of them.
func WWWRedirects(workload *models.NodeWorkload) map[string]string {
	redirects, hosts := map[string]string{}, Hosts(workload)
	for _, host := range hosts {
		bare, www := strings.CutPrefix(host, "www.")
		from := ""
		switch {
		case workload.WwwRedirect == "www" && www:
			from = bare
		case workload.WwwRedirect == "non-www" && !www:
			from = "www." + host
		}
		if from != "" && !slices.Contains(hosts, from) && ValidHost(from) {
			redirects[from] = host
		}
	}
	return redirects
}

// Hosts are the different hosts of the domains.
func Hosts(workload *models.NodeWorkload) []string {
	var hosts []string
	for _, route := range Routes(workload) {
		if !slices.Contains(hosts, route.Host) {
			hosts = append(hosts, route.Host)
		}
	}
	return hosts
}

// allow lets Caddy on an ingress Node connect to the port of a container.
type allow struct {
	source, destination string
	port                uint32
}

// loadIngress reads the routes of the cluster and what they need.
func (p *plan) loadIngress(u *apiwrite.Unit) error {
	workloads, err := models.List[models.NodeWorkload](u.Ctx, "id", "domain_routes IS NOT NULL AND "+placed, p.cluster.ID)
	if err != nil {
		return err
	}
	if err := p.loadAllows(u.Ctx, workloads); err != nil {
		return err
	}
	p.routes = routes(workloads)
	if len(p.routes) > maxRoutes {
		p.refuse("The cluster has more than 10,000 domains. Remove domains to apply ingress.")
	}
	return p.loadTLS(u)
}

func (p *plan) loadAllows(ctx context.Context, workloads []*models.NodeWorkload) error {
	type container struct {
		Workload int64   `db:"node_workload_id"`
		Main     *string `db:"container_ip"`
		Next     *string `db:"next_container_ip"`
	}
	containers, err := models.Select[container](ctx, `SELECT p.node_workload_id, p.container_ip, p.next_container_ip FROM node_workload_nodes p
JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1 ORDER BY p.node_workload_id, p.node_id, p.instance`, p.cluster.ID)
	if err != nil {
		return err
	}
	seen := map[allow]bool{}
	for _, workload := range workloads {
		for _, route := range Routes(workload) {
			for _, at := range containers {
				for _, address := range []*string{at.Main, at.Next} {
					if at.Workload != workload.ID || !filled(address) {
						continue
					}
					for _, node := range p.members {
						rule := allow{destination: *address, port: uint32(route.Port)}
						if !node.IsIngress || !filled(node.WireGuardIP) || validPort(route.Port) != nil {
							continue
						}
						if rule.source = *node.WireGuardIP; !seen[rule] {
							seen[rule] = true
							p.allows = append(p.allows, rule)
						}
					}
				}
			}
		}
	}
	return nil
}

func validPort(port int64) error {
	if port < 1 || port > 65535 {
		return errors.New("The port must be a number between 1 and 65535.")
	}
	return nil
}

// routes leaves out what Sentinel does not accept, because it refuses the whole list for one wrong route. A host belongs to its first
// workload.
func routes(workloads []*models.NodeWorkload) []*controlv1.IngressRoute {
	var list, redirects []*controlv1.IngressRoute
	owners, paths := map[string]int64{}, map[string]bool{}
	for _, workload := range workloads {
		schemes := map[string]string{} // All paths of a host have one scheme.
		for _, route := range Routes(workload) {
			if !ValidHost(route.Host) || !ValidPath(route.Path) || validPort(route.Port) != nil || paths[route.Host+route.Path] {
				continue
			}
			if owner, taken := owners[route.Host]; taken && owner != workload.ID {
				continue
			}
			owners[route.Host], paths[route.Host+route.Path] = workload.ID, true
			if schemes[route.Host] == "" {
				schemes[route.Host] = route.Scheme
			}
			served := &controlv1.IngressRoute{
				Host: route.Host, WorkloadId: workload.UUID, Namespace: "default", Port: uint32(route.Port), Path: route.Path,
				HttpOnly: schemes[route.Host] == "http", AllowHttp: !workload.ForceHTTPS, TemporaryRedirect: !workload.PermanentRedirect,
				Noindex: route.NoIndex, StripPath: route.Path != "" && workload.IsStripprefixEnabled,
			}
			setOptions(served, workload)
			list = append(list, served)
		}
		for from, to := range WWWRedirects(workload) {
			if schemes[to] != "" {
				redirects = append(redirects, &controlv1.IngressRoute{
					Host: from, RedirectHost: to, HttpOnly: schemes[to] == "http", AllowHttp: !workload.ForceHTTPS, TemporaryRedirect: !workload.PermanentRedirect,
				})
			}
		}
	}
	// A host that serves an application wins over a redirect. The order must be the same for each command of a revision.
	slices.SortStableFunc(redirects, func(a, b *controlv1.IngressRoute) int { return strings.Compare(a.Host, b.Host) })
	for _, redirect := range redirects {
		if _, taken := owners[redirect.Host]; !taken {
			owners[redirect.Host] = 0
			list = append(list, redirect)
		}
	}
	return list
}

// Served are the routes of one workload as Sentinel gets them. The network needs a new revision only when they change.
func Served(workload *models.NodeWorkload) []*controlv1.IngressRoute {
	return routes([]*models.NodeWorkload{workload})
}

// setOptions adds the protection, the headers, the sticky sessions and the maintenance mode of the workload to its route.
func setOptions(route *controlv1.IngressRoute, workload *models.NodeWorkload) {
	if workload.IsHTTPBasicAuthEnabled && filled(workload.HTTPBasicAuthUsername) && filled(workload.HTTPBasicAuthPasswordHash) {
		route.BasicAuthUsername, route.BasicAuthPasswordHash = *workload.HTTPBasicAuthUsername, *workload.HTTPBasicAuthPasswordHash
	}
	ranges, _ := workload.IngressAllowedIPs.Decode().([]any)
	for _, allowed := range ranges {
		route.AllowedIps = append(route.AllowedIps, apiwrite.String(allowed))
	}
	route.RequestHeaders, route.ResponseHeaders = headers(workload.IngressRequestHeaders), headers(workload.IngressResponseHeaders)
	route.Compress = workload.IsGzipEnabled

	application := !filled(workload.DatabaseType) && workload.PreviewOfID == nil
	if workload.IsStickySessionEnabled && application {
		// Every ingress Node must accept the cookie of the others, and the value must not change with each revision.
		mac := hmac.New(sha256.New, []byte(config.Get().App.Key))
		mac.Write([]byte("sticky-session:" + workload.UUID))
		route.StickySessionCookieName, route.StickySessionSecret = "lb", hex.EncodeToString(mac.Sum(nil))
		if filled(workload.StickySessionCookieName) {
			route.StickySessionCookieName = *workload.StickySessionCookieName
		}
		if workload.StickySessionMaxAge != nil {
			route.StickySessionMaxAgeSeconds = uint32(*workload.StickySessionMaxAge)
		}
	}
	if workload.IsMaintenanceEnabled && application && workload.NodeStackID == nil {
		route.Maintenance = true
		if workload.MaintenancePage != nil {
			route.MaintenancePage = *workload.MaintenancePage
		}
	}
}

func headers(stored *models.JSON) []*controlv1.IngressHeader {
	list, _ := stored.Decode().([]any)
	var out []*controlv1.IngressHeader
	for _, item := range list {
		if header, ok := item.(*apiwrite.Map); ok && header != nil {
			out = append(out, &controlv1.IngressHeader{Name: apiwrite.String(header.Get("name")), Value: apiwrite.String(header.Get("value"))})
		}
	}
	return out
}

// tls is how the ingress Nodes serve HTTPS. The issuer orders the certificates, and the others get them through Corrosion.
type tls struct {
	key, previous []byte // They seal the private keys in Corrosion. previous is set during a rotation.
	issuer        int64
	directory, ca string
	addresses     []string // Where the domains must point.
}

// loadTLS follows the stored issuer, so that one revision always has one content.
func (p *plan) loadTLS(u *apiwrite.Unit) error {
	if p.cluster.IngressTLSIssuerNodeID == nil {
		return nil
	}
	settings := config.Get()
	key, err := openKey(p.cluster.IngressTLSKey, u.Crypt)
	if err != nil {
		return err
	}
	if key == nil {
		key = make([]byte, 32)
		rand.Read(key)
		if err := models.UpdateQuietly(u.Ctx, p.cluster, apiwrite.M("ingress_tls_key", base64.StdEncoding.EncodeToString(key))); err != nil {
			return err
		}
	}
	previous, err := openKey(p.cluster.IngressTLSPreviousKey, u.Crypt)
	if err != nil {
		return err
	}
	p.tls = &tls{key: key, previous: previous, issuer: *p.cluster.IngressTLSIssuerNodeID, directory: settings.Nodes.ACMEDirectory}
	for _, node := range p.members {
		if address := ingressAddress(node); node.IsIngress && address != "" && !slices.Contains(p.tls.addresses, address) {
			p.tls.addresses = append(p.tls.addresses, address)
		}
	}
	if address, err := netip.ParseAddr(settings.Nodes.IngressIP); err == nil && !address.IsLoopback() && !slices.Contains(p.tls.addresses, address.String()) {
		p.tls.addresses = append(p.tls.addresses, address.String())
	}
	if file := settings.Nodes.ACMECAFile; file != "" {
		// Without the CA only the orders fail, and the pages show their error. The network must still work.
		text, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(text), "-----BEGIN CERTIFICATE-----") {
			log.Printf("WARN  nodes: cannot read a certificate from ACME_CA_FILE. The certificate issuer uses the root CAs of its system.")
		} else {
			p.tls.ca = string(text)
		}
	}
	return nil
}

func openKey(secret *models.Secret, key *crypt.Encrypter) ([]byte, error) {
	if secret == nil {
		return nil, nil
	}
	text, err := secret.Open(key)
	if err != nil || text == "" {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("The HTTPS key of the cluster is not valid.")
	}
	return raw, nil
}

func ingressAddress(node *models.Node) string {
	address, err := netip.ParseAddr(remote.NormalizeIP(node.IP))
	if err != nil {
		return ""
	}
	return address.Unmap().String()
}

// issuer selects the Node that orders the certificates. It stays the same until it cannot work, because each change needs a new
// revision on every Node. Without another connected Node it also stays, so a restart of the only server changes nothing.
func issuer(cluster *models.NodeCluster, members []*models.Node) *int64 {
	if config.Get().Nodes.ACMEDirectory == "" {
		return nil
	}
	var stored, connected *int64
	for _, node := range members {
		if !node.IsIngress || ingressAddress(node) == "" {
			continue
		}
		if cluster.IngressTLSIssuerNodeID != nil && *cluster.IngressTLSIssuerNodeID == node.ID {
			if stored = &node.ID; Connected(node) {
				return stored
			}
		}
		if supported, known := clusternode.Supports(node, protocol.CapabilityIngressTLS); connected == nil && Connected(node) && (supported || !known) {
			connected = &node.ID
		}
	}
	if connected != nil {
		return connected
	}
	return stored
}

func same(a, b *int64) bool { return a == b || a != nil && b != nil && *a == *b }

// rotated tells whether the issuer sealed everything with the new key of a rotation, so that the Nodes can forget the earlier one.
func rotated(cluster *models.NodeCluster, members []*models.Node, key *crypt.Encrypter) (bool, error) {
	previous, err := openKey(cluster.IngressTLSPreviousKey, key)
	if err != nil || previous == nil || cluster.IngressTLSIssuerNodeID == nil {
		return false, err
	}
	now, err := openKey(cluster.IngressTLSKey, key)
	if err != nil || now == nil {
		return false, err
	}
	sum := sha256.Sum256(now)
	return slices.ContainsFunc(members, func(node *models.Node) bool {
		return node.ID == *cluster.IngressTLSIssuerNodeID && apiwrite.String(clusternode.Metadata(node).Get("ingress_tls_key_id")) == hex.EncodeToString(sum[:])
	}), nil
}

// ingress gives every Node the routes and the internal names, because Sentinel writes them to Corrosion from any Node. Caddy runs only
// on an ingress Node.
func (p *plan) ingress(node *models.Node) step {
	request := &controlv1.IngressReconcileRequest{
		Enabled: node.IsIngress, CaddyVersion: caddyVersion, Revision: uint64(p.cluster.DesiredRevision), Routes: p.routes, Names: p.names,
	}
	if p.tls != nil && node.IsIngress {
		request.TlsEnabled, request.TlsKey, request.TlsPreviousKey = true, p.tls.key, p.tls.previous
		if p.tls.issuer == node.ID {
			request.TlsIssuer, request.AcmeDirectoryUrl, request.AcmeCaPem, request.IngressPublicIps = true, p.tls.directory, p.tls.ca, p.tls.addresses
		}
	}
	if node.IsIngress && reports(node, protocol.CapabilityIngressTrustedForwards) {
		request.TrustedForwardIps = p.trusted
	}
	return step{
		command: &controlv1.Command{CommandType: protocol.CapabilityIngressReconcile, Payload: &controlv1.Command_IngressReconcile{IngressReconcile: request}},
		request: request, time: commandTime,
		// The routes have password hashes and headers, and the request has the keys. An operation must not keep them.
		stored: &controlv1.IngressReconcileRequest{
			Enabled: request.GetEnabled(), CaddyVersion: request.GetCaddyVersion(), Revision: request.GetRevision(), Names: p.names,
			TlsEnabled: request.GetTlsEnabled(), TlsIssuer: request.GetTlsIssuer(), AcmeDirectoryUrl: request.GetAcmeDirectoryUrl(), IngressPublicIps: request.GetIngressPublicIps(),
		},
		check: func(r *controlv1.CommandResult) (any, *apiwrite.Map, *apiwrite.Map, error) {
			result := r.GetIngressReconcile()
			if result == nil || result.GetEnabled() != request.GetEnabled() || result.GetRevision() != request.GetRevision() ||
				result.GetRouteCount() != uint64(len(request.GetRoutes())) || result.GetNameCount() != uint64(len(request.GetNames())) ||
				result.GetTlsEnabled() != request.GetTlsEnabled() || request.GetEnabled() && !result.GetActive() {
				return nil, nil, nil, errUnsafe
			}
			return result, apiwrite.M("ingress_enabled", result.GetEnabled(), "ingress_active", result.GetActive(),
				"ingress_applied_revision", int64(result.GetRevision()), "ingress_route_count", int64(result.GetRouteCount()), "ingress_name_count", int64(result.GetNameCount()),
				"ingress_caddy_version", clusternode.Limit(result.GetCaddyVersion(), 100), "ingress_tls_enabled", result.GetTlsEnabled()), nil, nil
		},
	}
}

// firewallRules lets only the Caddy process of an ingress Node reach its containers. Another Node accepts the address of that Node.
func (p *plan) firewallRules(node *models.Node) (rules []*controlv1.FirewallRule, own []*controlv1.FirewallIngressRule) {
	for _, rule := range p.allows {
		if node.IsIngress && rule.source == *node.WireGuardIP {
			own = append(own, &controlv1.FirewallIngressRule{DestinationIp: rule.destination, Protocol: "tcp", Port: rule.port})
			continue
		}
		rules = append(rules, &controlv1.FirewallRule{SourceIp: rule.source, DestinationIp: rule.destination, Protocol: "tcp", Port: rule.port})
	}
	return rules, own
}

func firstIngress(members []*models.Node) (first *models.Node) {
	for _, node := range members {
		if node.IsIngress && (first == nil || node.Name < first.Name) {
			first = node
		}
	}
	return first
}

// GeneratedDomain is what the generated domains of a cluster end with: the wildcard domain of its first ingress server, or the sslip.io
// name of the address of that server. An sslip.io name gets HTTP, because a private address gets no certificate. The host is empty
// without an ingress server.
func GeneratedDomain(cluster *models.NodeCluster, members []*models.Node) (scheme, host string) {
	node := firstIngress(members)
	if node == nil {
		return "http", ""
	}
	if settings, ok := node.Settings.Decode().(*apiwrite.Map); ok && settings != nil && !apiwrite.Blank(settings.Get("wildcard_domain")) {
		address, err := url.Parse(apiwrite.String(settings.Get("wildcard_domain")))
		if err != nil {
			return "http", ""
		}
		if address.Scheme == "https" && cluster.IngressTLSIssuerNodeID != nil {
			return "https", address.Hostname()
		}
		return "http", address.Hostname()
	}
	ip := remote.NormalizeIP(node.IP)
	if settings := config.Get(); settings.Local() {
		ip = settings.Nodes.IngressIP
	}
	address, err := netip.ParseAddr(ip)
	if err != nil {
		return "http", ""
	}
	if address.Is6() {
		// A label cannot start or end with a hyphen.
		if strings.HasPrefix(ip, "::") {
			ip = "0" + ip
		}
		if strings.HasSuffix(ip, "::") {
			ip += "0"
		}
		ip = strings.ReplaceAll(ip, ":", "-")
	}
	return "http", ip + ".sslip.io"
}

// Certificate is what the issuer reported about a domain.
type Certificate struct {
	Host, Status, Error     string
	NotAfter, NextAttemptAt int64 // Unix seconds, or 0.
}

// Certificates are the newest reports by domain.
func Certificates(members []*models.Node) map[string]Certificate {
	newest, reports := int64(-1), map[string]Certificate{}
	for _, node := range members {
		metadata := clusternode.Metadata(node)
		list, ok := metadata.Get("ingress_certificates").([]any)
		at := apiwrite.Int(metadata.Get("ingress_certificates_at"))
		if !node.IsIngress || !ok || at <= newest {
			continue
		}
		newest = at
		clear(reports)
		for _, item := range list {
			if report, ok := item.(*apiwrite.Map); ok && report != nil {
				host := apiwrite.String(report.Get("host"))
				reports[host] = Certificate{host, apiwrite.String(report.Get("status")), apiwrite.String(report.Get("error")),
					apiwrite.Int(report.Get("not_after")), apiwrite.Int(report.Get("next_attempt_at"))}
			}
		}
	}
	return reports
}

// SetIngress starts or stops the proxy on a Node of the cluster. The caller checks that the user may change the cluster.
func SetIngress(u *apiwrite.Unit, cluster *models.NodeCluster, id int64, enabled bool) error {
	node, err := models.Lock[models.Node](u.Ctx, id)
	if err != nil {
		return err
	}
	if node == nil || node.NodeClusterID == nil || *node.NodeClusterID != cluster.ID {
		return errMoved
	}
	if node.IsIngress == enabled {
		return nil
	}
	if err := models.Update(u.Ctx, node, apiwrite.M("is_ingress", enabled)); err != nil {
		return err
	}
	_, err = Queue(u, cluster.ID)
	return err
}
