package nodesetup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodedns"
	"app/internal/phpvalue"
	"app/models"
)

const (
	maxNodes       = 100
	reconcileRoute = "ingress.reconcile.v1"
	// allocationLock keeps two new clusters from taking the same range.
	allocationLock = "node-cluster:cidr-allocation"
)

var privateRanges = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16")}

// ParseCIDR reads the range of a cluster. Its error text is for the user.
func ParseCIDR(text string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(text)
	switch {
	case err != nil || !prefix.Addr().Is4():
		return prefix, errors.New("The cluster CIDR must be a valid private IPv4 CIDR.")
	case prefix.Bits() > 25:
		return prefix, errors.New("The cluster CIDR must contain enough addresses for 100 Nodes.")
	case prefix != prefix.Masked():
		return prefix, errors.New("The cluster CIDR must use the network address.")
	case !slices.ContainsFunc(privateRanges, func(r netip.Prefix) bool { return r.Bits() <= prefix.Bits() && r.Contains(prefix.Addr()) }):
		return prefix, errors.New("The cluster CIDR must be a private IPv4 range.")
	}
	return prefix, nil
}

// CheckFree refuses a range that has the address of Coolify or overlaps another cluster of the team. The firewall of the cluster drops
// the traffic of hosts to its range.
func CheckFree(ctx context.Context, team, cluster int64, wanted netip.Prefix) error {
	coolify, err := coolifyAddress(ctx)
	if err != nil {
		return err
	}
	if wanted.Contains(coolify) {
		return &Problem{"cidr", "The cluster CIDR contains the Coolify server address " + coolify.String() + ". Choose a range that does not include it."}
	}
	used, err := usedRanges(ctx, team, cluster)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(used, wanted.Overlaps) {
		return &Problem{"cidr", "The cluster CIDR overlaps another cluster network of this team."}
	}
	return nil
}

func usedRanges(ctx context.Context, team, except int64) ([]netip.Prefix, error) {
	texts, err := models.PluckOwned[models.NodeCluster, string](ctx, team, "cidr", "id", "id<>$2", except)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Prefix, len(texts))
	for i, text := range texts {
		if out[i], err = netip.ParsePrefix(text); err != nil {
			return nil, fmt.Errorf("the range of a cluster: %w", err)
		}
	}
	return out, nil
}

// coolifyAddress is the zero address when Coolify has no IPv4 address. No range contains it.
func coolifyAddress(ctx context.Context) (netip.Addr, error) {
	settings, err := models.Find[models.InstanceSettings](ctx, 0)
	if err != nil || settings == nil {
		return netip.Addr{}, err
	}
	address, _ := netip.ParseAddr(phpvalue.OrEmpty(settings.PublicIPv4))
	return address, nil
}

// ValidateCIDRRule is the Laravel rule of App\Rules\PrivateIpv4Cidr for a request field.
func ValidateCIDRRule(_ *apiwrite.Validation, _ string, value any) []string {
	text, ok := value.(string)
	if !ok {
		return []string{"The cluster CIDR must be a valid private IPv4 CIDR."}
	}
	prefix, err := ParseCIDR(text)
	if err != nil {
		return []string{err.Error()}
	}
	for _, reserved := range []struct{ cidr, owner string }{{"10.88.0.0/16", "default Podman"}, {"172.17.0.0/16", "default Docker"}} {
		if prefix.Overlaps(netip.MustParsePrefix(reserved.cidr)) {
			return []string{"The cluster CIDR overlaps the " + reserved.owner + " network " + reserved.cidr + ". Choose another range."}
		}
	}
	return nil
}

// CreateCluster is App\Actions\Node\CreateNodeCluster. The caller holds allocationLock. A refused input is a Problem
// with the field "name" or "cidr".
func CreateCluster(u *apiwrite.Unit, team, user int64, name string, description, cidr *string) (*models.NodeCluster, error) {
	if taken, err := models.ExistsOwned[models.NodeCluster](u.Ctx, team, "name=$2", name); err != nil {
		return nil, err
	} else if taken {
		return nil, &Problem{"name", "The name has already been taken."}
	}
	var chosen netip.Prefix
	if cidr == nil || phpvalue.Trim(*cidr) == "" {
		var err error
		if chosen, err = freeRange(u.Ctx, team); err != nil {
			return nil, err
		}
	} else {
		var err error
		if chosen, err = ParseCIDR(*cidr); err != nil {
			return nil, &Problem{"cidr", err.Error()}
		}
		if err := CheckFree(u.Ctx, team, 0, chosen); err != nil {
			return nil, err
		}
	}
	var descriptionValue any
	if description != nil && phpvalue.Trim(*description) != "" {
		descriptionValue = *description
	}
	return models.Create[models.NodeCluster](u.Ctx, apiwrite.M("team_id", team, "created_by_user_id", user, "name", name,
		"description", descriptionValue, "cidr", chosen.String()))
}

// createCluster makes a cluster for the onboarding form, whose field errors use its names.
func createCluster(u *apiwrite.Unit, team, user int64, name string) (*models.NodeCluster, error) {
	cluster, err := CreateCluster(u, team, user, name, nil, nil)
	if problem, ok := errors.AsType[*Problem](err); ok && problem.Field == "name" {
		return nil, &Problem{"clusterName", "The cluster name has already been taken."}
	}
	return cluster, err
}

// freeRange gives the first free range from 10.240.0.0/24.
func freeRange(ctx context.Context, team int64) (netip.Prefix, error) {
	coolify, err := coolifyAddress(ctx)
	if err != nil {
		return netip.Prefix{}, err
	}
	used, err := usedRanges(ctx, team, 0)
	if err != nil {
		return netip.Prefix{}, err
	}
	for i := range 4096 {
		candidate := netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(240 + i/256), byte(i % 256), 0}), 24)
		if !candidate.Contains(coolify) && !slices.ContainsFunc(used, candidate.Overlaps) {
			return candidate, nil
		}
	}
	return netip.Prefix{}, &Problem{"cidr", "No automatic cluster CIDR is available."}
}

// KnownAddresses are the IPv4 addresses that Coolify knows for the Node: those of its SSH address and its WireGuard endpoint, and
// those in its metadata. It can ask a DNS server, so call it before Assign and outside a transaction.
func KnownAddresses(ctx context.Context, node *models.Node) []netip.Addr {
	texts := []string{node.IP}
	if _, err := netip.ParseAddr(node.IP); err != nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		found, _ := net.DefaultResolver.LookupHost(ctx, node.IP)
		texts = append(texts, found...)
	}
	if node.WireGuardEndpoint != nil {
		host, _, _ := strings.Cut(*node.WireGuardEndpoint, ":")
		texts = append(texts, host)
	}
	texts = appendTexts(texts, clusternode.Metadata(node))
	addresses := []netip.Addr{}
	for _, text := range texts {
		if address, err := netip.ParseAddr(text); err == nil && address.Is4() {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

func appendTexts(texts []string, value any) []string {
	switch v := value.(type) {
	case string:
		return append(texts, v)
	case []any:
		for _, item := range v {
			texts = appendTexts(texts, item)
		}
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			texts = appendTexts(texts, v.Get(key))
		}
	}
	return texts
}

// Assign puts a Node in a cluster of its team, with a free address and a free range for its workloads. The caller locks first the
// cluster, then the Node, and starts the network run after the commit.
func Assign(u *apiwrite.Unit, cluster *models.NodeCluster, node *models.Node, known []netip.Addr) error {
	refuse := func(format string, values ...any) error {
		return &Problem{"clusterUuid", fmt.Sprintf(format, values...)}
	}
	joined := node.NodeClusterID != nil && *node.NodeClusterID == cluster.ID
	switch {
	case cluster.TeamID != node.TeamID:
		return refuse("The server and cluster must belong to the same team.")
	case joined && phpvalue.OrEmpty(node.WireGuardIP) != "" && phpvalue.OrEmpty(node.WorkloadCIDR) != "":
		return nil
	case node.NodeClusterID != nil && !joined:
		return refuse("The server already belongs to another cluster. Remove it before assigning it again.")
	}
	// The network of this cluster replaces an interface with the same name. Another one must go first.
	if leave, ok := node.NetworkPendingLeave.Decode().(*apiwrite.Map); ok && leave != nil && leave.Get("interface") != any(cluster.WireGuardInterface) {
		return refuse("The server has not removed the network interface %s of its previous cluster yet. Bring the server online so Coolify can finish the cleanup, then assign it again.", apiwrite.String(leave.Get("interface")))
	}
	if node.NodeClusterID == nil {
		if supported, known := clusternode.Supports(node, "ingress.route_options.v1"); !(supported && known) {
			protected, err := hasProtectedIngressRoutes(u.Ctx, cluster.ID)
			if err != nil {
				return err
			}
			if protected {
				return refuse("A domain of this cluster uses basic auth or an IP allow list, and the Sentinel of this server does not support them. Upgrade Sentinel on this server first. Otherwise the cluster cannot protect these domains.")
			}
		}
		if supported, known := clusternode.Supports(node, "ingress.maintenance.v1"); !(supported && known) {
			maintenance, err := hasMaintenanceIngressRoutes(u.Ctx, cluster.ID)
			if err != nil {
				return err
			}
			if maintenance {
				return refuse("An application of this cluster is in maintenance mode, and the Sentinel of this server does not support it. Upgrade Sentinel on this server first. Otherwise the cluster cannot show the maintenance page.")
			}
		}
	}
	prefix, err := netip.ParsePrefix(cluster.CIDR)
	if err != nil {
		return fmt.Errorf("the range of the cluster: %w", err)
	}
	members, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1 AND id<>$2", cluster.ID, node.ID)
	if err != nil {
		return err
	}
	addresses, ranges, hasIngress := map[string]bool{}, map[string]bool{}, false
	for _, member := range members {
		addresses[phpvalue.OrEmpty(member.WireGuardIP)] = true
		ranges[phpvalue.OrEmpty(member.WorkloadCIDR)] = true
		hasIngress = hasIngress || member.IsIngress
	}
	address, workloads, ingress := phpvalue.OrEmpty(node.WireGuardIP), phpvalue.OrEmpty(node.WorkloadCIDR), node.IsIngress
	if !joined {
		for _, own := range known {
			if prefix.Contains(own) {
				return refuse("The server address %s is inside the cluster CIDR %s. The cluster firewall drops host traffic to this range, which can cut SSH and DNS. Use a cluster range that does not include server, LAN, VPC, or DNS resolver addresses.", own, cluster.CIDR)
			}
		}
		if len(members) >= maxNodes {
			return refuse("A full-mesh cluster supports at most 100 servers.")
		}
		if address = freeAddress(prefix, addresses); address == "" {
			return refuse("No server address is available in this cluster.")
		}
		// A cluster serves domains from the start: the first server is its ingress server.
		supported, reported := clusternode.Supports(node, reconcileRoute)
		ingress = ingress || !hasIngress && (supported || !reported)
	}
	if workloads == "" {
		if workloads = freeWorkloadRange(ranges); workloads == "" {
			return refuse("No workload subnet is available.")
		}
	}
	if err := models.Update(u.Ctx, node, apiwrite.M("node_cluster_id", cluster.ID, "wireguard_ip", address, "workload_cidr", workloads,
		"is_ingress", ingress, "network_applied_revision", nil, "network_pending_leave", nil)); err != nil {
		return err
	}
	nodedns.QueueCluster(u, cluster.ID)
	return models.Update(u.Ctx, cluster, apiwrite.M("desired_revision", cluster.DesiredRevision+1))
}

func hasProtectedIngressRoutes(ctx context.Context, cluster int64) (bool, error) {
	workloads, err := RoutedWorkloads(ctx, cluster)
	if err != nil {
		return false, err
	}
	for _, workload := range workloads {
		if workload.IsHTTPBasicAuthEnabled && phpvalue.OrEmpty(workload.HTTPBasicAuthPasswordHash) != "" {
			return true, nil
		}
		if list, ok := workload.IngressAllowedIPs.Decode().([]any); ok && len(list) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func hasMaintenanceIngressRoutes(ctx context.Context, cluster int64) (bool, error) {
	workloads, err := RoutedWorkloads(ctx, cluster)
	if err != nil {
		return false, err
	}
	for _, workload := range workloads {
		if workload.IsMaintenanceEnabled && phpvalue.OrEmpty(workload.DatabaseType) == "" && workload.PreviewOfID == nil && workload.NodeStackID == nil {
			return true, nil
		}
	}
	return false, nil
}

// RoutedWorkloads are the applications with domains that run on a Node of the cluster.
func RoutedWorkloads(ctx context.Context, cluster int64) ([]*models.NodeWorkload, error) {
	list, err := models.List[models.NodeWorkload](ctx, "id", `team_id=(SELECT team_id FROM node_clusters WHERE id=$1) AND preview_of_id IS NULL
 AND domain_routes IS NOT NULL AND EXISTS (SELECT 1 FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE p.node_workload_id=node_workloads.id AND n.node_cluster_id=$1)`, cluster)
	if err != nil {
		return nil, err
	}
	out := []*models.NodeWorkload{}
	for _, workload := range list {
		if routes, ok := workload.DomainRoutes.Decode().([]any); ok && len(routes) > 0 {
			out = append(out, workload)
		}
	}
	return out, nil
}

// freeAddress starts at the second address of the range and leaves out the broadcast address.
func freeAddress(prefix netip.Prefix, used map[string]bool) string {
	for address := prefix.Masked().Addr().Next().Next(); prefix.Contains(address.Next()); address = address.Next() {
		if !used[address.String()] {
			return address.String()
		}
	}
	return ""
}

// freeWorkloadRange returns a /24 of 198.18.0.0/15. Hosts, private clouds, Tailscale, Docker and Podman do not use this range by default.
func freeWorkloadRange(used map[string]bool) string {
	for i := range 512 {
		if candidate := fmt.Sprintf("198.%d.%d.0/24", 18+i/256, i%256); !used[candidate] {
			return candidate
		}
	}
	return ""
}
