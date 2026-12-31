package workload

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/compose"
	"app/internal/domains"
	"app/internal/nodenetwork"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
	"google.golang.org/protobuf/proto"
)

const maxDomains = 20

// DNSSuffix is the end of the internal names in the network of a cluster.
const DNSSuffix = ".default.coolify.internal"

// StackSearchDomain is the end of the internal names of the services of a stack: a service has the address <service>.<this name>.
func StackSearchDomain(label string) string { return label + ".coolify.internal" }

// Domain is a public domain as a user writes it.
type Domain struct {
	Scheme, Host, Port, Path string
	NoIndex                  bool
	url                      string // The full URL, when the request has one.
}

// Invalid has the errors of the fields of a form or a request. The names are those of the REST API.
type Invalid struct{ Errors *apiwrite.Errors }

func (i *Invalid) Error() string { return i.Errors.First() }

func invalid(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return &Invalid{errs}
}

// Redirects are the changed redirect settings.
type Redirects struct {
	WWW              *string // "both", "www" or "non-www".
	HTTPS, Permanent *bool
}

// SettingsChange is a change of what the ingress servers do for an application. A nil part stays the same.
type SettingsChange struct {
	// Domains gets the current domains and gives the new list.
	Domains   func([]Domain) []Domain
	Redirects Redirects
	Options   *apiwrite.Input // See checkOptions.
	// Sees tells whether the user may see the resource that already has a domain. Without access its name stays hidden.
	Sees func(domains.Place) (bool, error)
}

// supportsOptions refuses maintenance mode, basic auth and the IP allow list when a Sentinel of the cluster is too old: it would
// serve the application without them (decisions 0031 and 0052). values has the columns that change.
func supportsOptions(u *apiwrite.Unit, workload *models.NodeWorkload, values *apiwrite.Map) error {
	enabled := func(column string, stored bool) bool {
		if values.Has(column) {
			return apiwrite.Bool(values.Get(column))
		}
		return stored
	}
	hash := text(workload.HTTPBasicAuthPasswordHash)
	if values.Has("http_basic_auth_password_hash") {
		hash = apiwrite.String(values.Get("http_basic_auth_password_hash"))
	}
	allowed, _ := workload.IngressAllowedIPs.Decode().([]any)
	if values.Has("ingress_allowed_ips") {
		allowed, _ = values.Get("ingress_allowed_ips").([]any)
	}
	for _, option := range []struct {
		used                         bool
		capability, key, description string
	}{
		{enabled("is_http_basic_auth_enabled", workload.IsHTTPBasicAuthEnabled) && hash != "" || len(allowed) > 0,
			protocol.CapabilityIngressRouteOptions, "ingress", "Basic auth and the IP allow list need"},
		{enabled("is_maintenance_enabled", workload.IsMaintenanceEnabled) && SupportsMaintenanceMode(workload),
			protocol.CapabilityIngressMaintenance, "is_maintenance_enabled", "Maintenance mode needs"},
	} {
		if !option.used {
			continue
		}
		old, err := clusternode.WithoutCapability(u.Ctx, workload.ID, option.capability)
		if err != nil {
			return err
		}
		if len(old) > 0 {
			return invalid(option.key, option.description+" Sentinel with "+option.capability+" on every server of the cluster. Upgrade Sentinel on "+strings.Join(old, ", ")+" first.")
		}
	}
	return nil
}

// SaveIngress saves the domains, the redirects and the proxy options of an application. The ingress servers apply them without a new
// deployment. An *Invalid or a *Refusal saves nothing.
//
// It commits what the caller wrote before. The caller checks that the user may change the application.
func SaveIngress(u *apiwrite.Unit, id int64, change SettingsChange) error {
	return LockDomains(u, func() error {
		workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
		if err != nil {
			return err
		}
		if workload == nil {
			return errGone
		}
		if IsDatabase(workload) {
			return invalid("domains", "A database cannot have a domain.")
		}
		before, values := nodenetwork.Served(workload), apiwrite.M()
		if change.Domains != nil {
			routes, hosts, err := checkDomains(change.Domains(currentDomains(workload)))
			if err != nil {
				return err
			}
			if err := checkFree(u, workload, hosts, change.Sees); err != nil {
				return err
			}
			values.Set("domains", listOrNil(hosts))
			values.Set("domain_routes", listOrNil(routes))
		}
		if www := change.Redirects.WWW; www != nil {
			if !slices.Contains([]string{"both", "www", "non-www"}, *www) {
				return invalid("www_redirect", "The selected www redirect is invalid.")
			}
			values.Set("www_redirect", *www)
		}
		if change.Redirects.HTTPS != nil {
			values.Set("force_https", *change.Redirects.HTTPS)
		}
		if change.Redirects.Permanent != nil {
			values.Set("permanent_redirect", *change.Redirects.Permanent)
		}
		if change.Options != nil {
			if err := checkOptions(u, workload, *change.Options, values); err != nil {
				return err
			}
		}
		if err := supportsOptions(u, workload, values); err != nil {
			return err
		}
		previous := nodenetwork.Routes(workload)
		if err := models.Update(u.Ctx, workload, values); err != nil {
			return err
		}
		if change.Domains != nil && workload.NodeStackID != nil {
			if err := OnStackDomains(u, workload, previous); err != nil {
				return err
			}
		}
		if slices.EqualFunc(before, nodenetwork.Served(workload), func(a, b *controlv1.IngressRoute) bool { return proto.Equal(a, b) }) {
			return nil
		}
		return queueNetworks(u, id)
	})
}

var errGone = &Refusal{Message: "The resource no longer exists."}

func listOrNil[T any](list []T) any {
	if len(list) == 0 {
		return nil
	}
	out := make([]any, len(list))
	for i, item := range list {
		out[i] = item
	}
	return out
}

func clustersOf(u *apiwrite.Unit, workload int64) ([]int64, error) {
	return models.Pluck[models.NodeCluster, int64](u.Ctx, "id", "id",
		"id IN (SELECT n.node_cluster_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE p.node_workload_id=$1)", workload)
}

func queueNetworks(u *apiwrite.Unit, workload int64) error {
	clusters, err := clustersOf(u, workload)
	if err != nil {
		return err
	}
	for _, cluster := range clusters {
		if _, err := nodenetwork.Queue(u, cluster); err != nil {
			return err
		}
	}
	return nil
}

func currentDomains(workload *models.NodeWorkload) []Domain {
	return toDomains(nodenetwork.Routes(workload))
}

func toDomains(routes []nodenetwork.Route) []Domain {
	list := []Domain{}
	for _, route := range routes {
		list = append(list, Domain{Scheme: route.Scheme, Host: route.Host, Port: strconv.FormatInt(route.Port, 10), Path: route.Path, NoIndex: route.NoIndex})
	}
	return list
}

// ParseDomain splits a full URL that the user pasted into the field of the host. The other fields fill its missing parts.
func ParseDomain(domain Domain) Domain {
	if !strings.Contains(domain.Host, "://") {
		return domain
	}
	parts := compose.SplitDomain(strings.TrimSpace(domain.Host))
	domain.Scheme, domain.Host = parts.Scheme, parts.Host
	if parts.Port != "" {
		domain.Port = parts.Port
	}
	if parts.Path != "" {
		domain.Path = parts.Path
	}
	return domain
}

// FromURLs is SettingsChange.Domains for a full list of URLs, for example "https://app.example.com:3000/api". The port is the one of
// the container. Without it, the domain keeps its port, or gets the port of the first domain, or 80.
func FromURLs(urls []string) func([]Domain) []Domain {
	return func(current []Domain) []Domain {
		list := []Domain{}
		for _, address := range urls {
			if address = strings.TrimSpace(address); address == "" {
				continue
			}
			if !strings.Contains(address, "://") {
				address = "https://" + address
			}
			domain := ParseDomain(Domain{Host: address}).normalized()
			domain.url = address
			at := slices.IndexFunc(current, func(other Domain) bool { return other.Host == domain.Host && other.Path == domain.Path })
			if at >= 0 {
				domain.NoIndex = current[at].NoIndex
			}
			if domain.Port == "" {
				switch {
				case at >= 0:
					domain.Port = current[at].Port
				case len(current) > 0:
					domain.Port = current[0].Port
				default:
					domain.Port = "80"
				}
			}
			list = append(list, domain)
		}
		return list
	}
}

func (d Domain) normalized() Domain {
	d.Scheme, d.Host, d.Port, d.Path = strings.ToLower(strings.TrimSpace(d.Scheme)), strings.ToLower(strings.TrimSpace(d.Host)), strings.TrimSpace(d.Port), strings.TrimSpace(d.Path)
	if d.Path != "" && !strings.HasPrefix(d.Path, "/") {
		d.Path = "/" + d.Path
	}
	d.Path = strings.TrimRight(d.Path, "/")
	return d
}

// checkDomains gives the values of the columns domain_routes and domains.
func checkDomains(list []Domain) (routes []*apiwrite.Map, hosts []string, err error) {
	fail := func(message string) ([]*apiwrite.Map, []string, error) { return nil, nil, invalid("domains", message) }
	if len(list) > maxDomains {
		return fail("Use at most " + strconv.Itoa(maxDomains) + " domains.")
	}
	schemes, seen := map[string]string{}, map[string]bool{}
	for _, domain := range list {
		domain = domain.normalized()
		if domain.Scheme != "http" && domain.Scheme != "https" {
			return fail("Use http or https for a domain.")
		}
		if domain.Host == "" && domain.url != "" {
			return fail(domain.url + " is not a valid URL, like https://app.example.com:3000.")
		}
		if message := hostError(domain.Host); message != "" {
			return fail(message)
		}
		port, err := strconv.ParseUint(domain.Port, 10, 16)
		switch {
		case domain.Port == "":
			return fail("Set the container port that receives HTTP traffic.")
		case err != nil || port == 0:
			return fail("The port must be a number between 1 and 65535.")
		case strings.ContainsAny(domain.Path, "?#"):
			return fail("Enter the path " + domain.Path + " without a query or fragment.")
		case !nodenetwork.ValidPath(domain.Path):
			return fail(domain.Path + " is not a valid path, like /api.")
		case seen[domain.Host+domain.Path]:
			return fail(domain.Scheme + "://" + domain.Host + domain.Path + " is listed more than once.")
		case schemes[domain.Host] != "" && schemes[domain.Host] != domain.Scheme:
			return fail("All paths of " + domain.Host + " must use the same protocol.")
		}
		if schemes[domain.Host] == "" {
			hosts = append(hosts, domain.Host)
		}
		seen[domain.Host+domain.Path], schemes[domain.Host] = true, domain.Scheme
		routes = append(routes, apiwrite.M("scheme", domain.Scheme, "host", domain.Host, "port", int64(port), "path", domain.Path, "noindex", domain.NoIndex))
	}
	return routes, hosts, nil
}

func hostError(host string) string {
	_, notIP := netip.ParseAddr(strings.Trim(host, "[]"))
	switch {
	case host == "":
		return "Enter a domain."
	case strings.Contains(host, "://"):
		return "Enter " + host + " without http:// or https://."
	case strings.Contains(host, "*"):
		return host + " is a wildcard domain. Wildcard domains are not supported yet."
	case notIP == nil:
		return host + " is an IP address. Use a domain name."
	case strings.Contains(host, "/"):
		return "Enter " + host + " without a path."
	case strings.Contains(host, ":"):
		return "Enter " + host + " without a port. Set the port in its own field."
	case !strings.Contains(host, "."):
		return host + " is not a fully qualified domain, like app.example.com."
	case !nodenetwork.ValidHost(host):
		return host + " is not a valid domain. Use letters, numbers, hyphens and dots."
	}
	return ""
}

// checkFree refuses a domain that another resource of the team has. A cluster serves only its own team, so other teams do not count.
func checkFree(u *apiwrite.Unit, workload *models.NodeWorkload, hosts []string, sees func(domains.Place) (bool, error)) error {
	if len(hosts) == 0 {
		return nil
	}
	users, err := domains.ClusterUsers(u.Ctx, workload.TeamID, hosts, workload.ID)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return invalid("domains", users[0].Host+" is already used by another application.")
	}
	message, err := domains.ServerUse(u, workload.TeamID, hosts, sees)
	if err == nil && message != "" {
		err = invalid("domains", message)
	}
	return err
}

// RenameDNS changes the name of an application in the network of its cluster. renamed is false when it has the name already. The caller
// checks that the user may change the application.
func RenameDNS(u *apiwrite.Unit, id int64, name string) (renamed bool, err error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !dnsLabel.MatchString(name) {
		return false, invalid("internal_dns_name", "Use lowercase letters, numbers, and hyphens. Do not start or end with a hyphen.")
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
	if err != nil {
		return false, err
	}
	if workload == nil {
		return false, errGone
	}
	clusters, err := clustersOf(u, id)
	if err != nil {
		return false, err
	}
	if len(clusters) == 0 {
		return false, refuse("The internal DNS name is assigned when the resource is placed on a server.")
	}
	if text(workload.InternalDNSName) == name {
		return false, nil
	}
	for _, cluster := range clusters {
		// The lock of the cluster protects its names, see ensureDNSName.
		if _, err := models.Lock[models.NodeCluster](u.Ctx, cluster); err != nil {
			return false, err
		}
	}
	taken, err := models.Exists[models.NodeWorkload](u.Ctx, `id<>$1 AND internal_dns_name=$2 AND id IN (SELECT p.node_workload_id FROM node_workload_nodes p
 JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=ANY($3))`, id, name, clusters)
	if err != nil {
		return false, err
	}
	if taken {
		return false, invalid("internal_dns_name", "This internal DNS name is already in use in this mesh.")
	}
	if err := models.Update(u.Ctx, workload, apiwrite.M("internal_dns_name", name)); err != nil {
		return false, err
	}
	return true, queueNetworks(u, id)
}
