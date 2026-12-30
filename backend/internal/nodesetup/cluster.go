package nodesetup

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/phpvalue"
	"app/models"
)

const (
	maxNodes       = 100
	reconcileRoute = "ingress.reconcile.v1"
	// allocationLock keeps two new clusters from taking the same range.
	allocationLock = "node-cluster:cidr-allocation"
)

// createCluster makes a cluster with the first free range from 10.240.0.0/24. The caller holds allocationLock.
func createCluster(u *apiwrite.Unit, team, user int64, name string) (*models.NodeCluster, error) {
	if taken, err := models.ExistsOwned[models.NodeCluster](u.Ctx, team, "name=$2", name); err != nil {
		return nil, err
	} else if taken {
		return nil, &Problem{"clusterName", "The cluster name has already been taken."}
	}
	// Each cluster is its own mesh, and a Node is in one cluster, so only the clusters of one team must not overlap.
	used, err := models.PluckOwned[models.NodeCluster, string](u.Ctx, team, "cidr", "id", "true")
	if err != nil {
		return nil, err
	}
	settings, err := models.Find[models.InstanceSettings](u.Ctx, 0)
	if err != nil {
		return nil, err
	}
	coolify := ""
	if settings != nil {
		coolify = phpvalue.OrEmpty(settings.PublicIPv4)
	}
	cidr, err := freeRange(used, coolify)
	if err != nil {
		return nil, err
	}
	return models.Create[models.NodeCluster](u.Ctx, apiwrite.M("team_id", team, "created_by_user_id", user, "name", name, "description", nil, "cidr", cidr))
}

// freeRange never returns the range of the Coolify server, because the firewall of the cluster drops the traffic of hosts to its range.
func freeRange(used []string, coolify string) (string, error) {
	taken := make([]netip.Prefix, len(used))
	for i, text := range used {
		var err error
		if taken[i], err = netip.ParsePrefix(text); err != nil {
			return "", fmt.Errorf("the range of a cluster: %w", err)
		}
	}
	address, _ := netip.ParseAddr(coolify)
next:
	for i := range 4096 {
		candidate := netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(240 + i/256), byte(i % 256), 0}), 24)
		if candidate.Contains(address) {
			continue
		}
		for _, prefix := range taken {
			if prefix.Overlaps(candidate) {
				continue next
			}
		}
		return candidate.String(), nil
	}
	return "", &Problem{"clusterName", "No automatic cluster CIDR is available."}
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
//
// PHP also refuses a Sentinel that cannot protect the domains of the cluster (basic auth, IP allow list, maintenance page). Go
// serves no domains of clusters yet.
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
	return models.Update(u.Ctx, cluster, apiwrite.M("desired_revision", cluster.DesiredRevision+1))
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
