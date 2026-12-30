package nodenetwork

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/compose/php"
	"app/internal/nodelink"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const (
	corrosionVersion = "v1.0.0"
	caddyVersion     = "v2.11.7" // The release that Sentinel pins.
	gossipPort       = "8787"
	firewallTable    = "coolify_cluster"
	maxNames         = 10_000
)

var required = []string{
	protocol.CapabilityWireguardKeyEnsure, protocol.CapabilityWireguardReconcile, protocol.CapabilityFirewallReconcile,
	protocol.CapabilityCorrosionInspect, protocol.CapabilityCorrosionReconcile, protocol.CapabilityIngressReconcile,
}

var errUnsafe = errors.New("Sentinel returned unsafe or incomplete network state.")

// plan has what the commands for each Node of the cluster are made of.
type plan struct {
	cluster *models.NodeCluster
	members []*models.Node
	probe   string // The host where the Sentinels connect. The firewall change is rolled back when a Node cannot reach it.
	names   []*controlv1.WorkloadName
	blocked []string // Container addresses that cannot connect outside the cluster.
	refused error    // The cluster uses something that this package cannot apply yet.
}

// plan is nil when the cluster is gone.
func (r *reconciler) plan(ctx context.Context) (p *plan, err error) {
	err = r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		// The lock keeps a change and its new revision together: Sentinel refuses one revision with two contents.
		cluster, err := models.Lock[models.NodeCluster](u.Ctx, r.Cluster)
		if err != nil || cluster == nil {
			return err
		}
		p = &plan{cluster: cluster}
		if p.members, err = clusterNodes(u.Ctx, cluster.ID); err != nil {
			return err
		}
		if address, err := nodelink.PublicURL(u.Ctx); err == nil {
			p.probe = address.Hostname()
		}
		if p.refused, err = unsupported(u.Ctx, cluster.ID); err != nil {
			return err
		}
		if p.names, err = names(u.Ctx, cluster.ID); err != nil {
			return err
		}
		if len(p.names) > maxNames && p.refused == nil {
			p.refused = errors.New("The cluster has more than 10,000 internal DNS names. Remove applications to apply the network.")
		}
		p.blocked, err = blocked(u.Ctx, cluster.ID)
		return err
	})
	return p, err
}

const placed = "id IN (SELECT p.node_workload_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1)"

// unsupported finds what would be missing on the Nodes without a notice, because no command here has it.
func unsupported(ctx context.Context, cluster int64) (refused, err error) {
	var found []string
	check := func(name string, exists bool, failed error) {
		if exists {
			found = append(found, name)
		}
		err = errors.Join(err, failed)
	}
	exists, failed := models.Exists[models.NodeFirewallRule](ctx, "node_cluster_id=$1", cluster)
	check("firewall rules", exists, failed)
	exists, failed = models.Exists[models.NodePublishedPort](ctx, "node_cluster_id=$1", cluster)
	check("published ports", exists, failed)
	exists, failed = models.Exists[models.NodeStack](ctx, "node_cluster_id=$1", cluster)
	check("stacks", exists, failed)
	exists, failed = models.Exists[models.NodeWorkload](ctx, "domain_routes IS NOT NULL AND CAST(domain_routes AS TEXT) NOT IN ('[]', '{}', 'null') AND "+placed, cluster)
	check("domains", exists, failed)
	if err == nil && len(found) > 0 {
		refused = errors.New("The cluster has " + strings.Join(found, ", ") + ". This version of Coolify cannot apply them to a cluster network yet.")
	}
	return refused, err
}

var label = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

// names are the internal DNS names of the workloads. Sentinel refuses the whole list for one wrong or double name.
func names(ctx context.Context, cluster int64) ([]*controlv1.WorkloadName, error) {
	workloads, err := models.List[models.NodeWorkload](ctx, "id", "internal_dns_name IS NOT NULL AND "+placed, cluster)
	if err != nil {
		return nil, err
	}
	var list []*controlv1.WorkloadName
	seen := map[string]bool{}
	for _, workload := range workloads {
		name := *workload.InternalDNSName
		if label.MatchString(name) && !seen[name] {
			seen[name] = true
			list = append(list, &controlv1.WorkloadName{Name: name, WorkloadId: workload.UUID, Namespace: "default"})
		}
	}
	return list, nil
}

func blocked(ctx context.Context, cluster int64) ([]string, error) {
	type addresses struct {
		Main *string `db:"container_ip"`
		Next *string `db:"next_container_ip"`
	}
	rows, err := models.Select[addresses](ctx, `SELECT p.container_ip, p.next_container_ip FROM node_workload_nodes p
JOIN nodes n ON n.id=p.node_id JOIN node_workloads w ON w.id=p.node_workload_id LEFT JOIN node_workloads o ON o.id=w.preview_of_id
WHERE n.node_cluster_id=$1 AND (NOT w.is_outbound_enabled OR NOT o.is_outbound_enabled)`, cluster)
	var list []string
	for _, row := range rows {
		for _, address := range []*string{row.Main, row.Next} {
			if filled(address) {
				list = append(list, *address)
			}
		}
	}
	slices.Sort(list)
	return slices.Compact(list), err
}

// step is one command with its operation.
type step struct {
	command *controlv1.Command
	request any // The message in the command.
	time    time.Duration
	// check validates the result. It returns the message to store, and the metadata and columns of the Node.
	check func(*controlv1.CommandResult) (result any, values, columns *apiwrite.Map, err error)
	// newPeer means that success changes the peers of the other Nodes, so they need a new revision.
	newPeer bool
}

func keyStep(cluster *models.NodeCluster) step {
	request := &controlv1.WireguardKeyEnsureRequest{Interface: cluster.WireGuardInterface}
	return step{
		command: &controlv1.Command{CommandType: protocol.CapabilityWireguardKeyEnsure, Payload: &controlv1.Command_WireguardKeyEnsure{WireguardKeyEnsure: request}},
		request: request, time: keyTime, newPeer: true,
		check: func(r *controlv1.CommandResult) (any, *apiwrite.Map, *apiwrite.Map, error) {
			result := r.GetWireguardKeyEnsure()
			if !isKey(result.GetPublicKey()) {
				return nil, nil, nil, errors.New("The server did not report a WireGuard public key.")
			}
			return result, nil, apiwrite.M("wireguard_public_key", result.GetPublicKey()), nil
		},
	}
}

func isKey(text string) bool {
	key, err := base64.StdEncoding.DecodeString(text)
	return err == nil && len(key) == 32
}

func (p *plan) wireguard(node *models.Node) step {
	request := &controlv1.WireguardReconcileRequest{
		Interface: p.cluster.WireGuardInterface, Address: *node.WireGuardIP + "/32", ListenPort: uint32(p.cluster.WireGuardPort),
		Revision: uint64(p.cluster.DesiredRevision), FluxProbeHost: p.probe,
	}
	for _, peer := range p.peers(node) {
		endpoint := endpointHost(peer.IP) + ":" + strconv.FormatInt(p.cluster.WireGuardPort, 10)
		if filled(peer.WireGuardEndpoint) {
			endpoint = *peer.WireGuardEndpoint
		}
		request.Peers = append(request.Peers, &controlv1.WireguardPeer{
			PublicKey: *peer.WireGuardPublicKey, Endpoint: endpoint, AllowedIps: []string{*peer.WireGuardIP + "/32", *peer.WorkloadCIDR},
			PersistentKeepaliveSeconds: 25,
		})
	}
	return step{
		command: &controlv1.Command{CommandType: protocol.CapabilityWireguardReconcile, Payload: &controlv1.Command_WireguardReconcile{WireguardReconcile: request}},
		request: request, time: commandTime,
		check: func(r *controlv1.CommandResult) (any, *apiwrite.Map, *apiwrite.Map, error) {
			result := r.GetWireguardReconcile()
			state := result.GetState()
			if !result.GetRollbackCancelled() || state == nil || state.GetDrifted() || state.GetAppliedRevision() != request.GetRevision() ||
				state.GetListenPort() != request.GetListenPort() || !isKey(state.GetPublicKey()) || len(state.GetPeers()) != len(request.GetPeers()) {
				return nil, nil, nil, errUnsafe
			}
			columns := apiwrite.M("wireguard_public_key", state.GetPublicKey(), "network_applied_revision", int64(state.GetAppliedRevision()),
				"network_observed_state", document(state), "wireguard_last_handshake_at", nil)
			newest := int64(0)
			for _, peer := range state.GetPeers() {
				newest = max(newest, peer.GetLatestHandshakeUnixSeconds())
			}
			if newest > 0 {
				columns.Set("wireguard_last_handshake_at", time.Unix(newest, 0).UTC())
			}
			return result, nil, columns, nil
		},
	}
}

func (p *plan) firewall(node *models.Node) step {
	request := &controlv1.FirewallReconcileRequest{
		Revision: uint64(p.cluster.DesiredRevision), WireguardPort: uint32(p.cluster.WireGuardPort), WireguardInterface: p.cluster.WireGuardInterface,
		ClusterCidr: p.cluster.CIDR, LocalNodeIp: *node.WireGuardIP, FluxProbeHost: p.probe,
	}
	for _, member := range p.members {
		if filled(member.WorkloadCIDR) {
			request.WorkloadCidrs = append(request.WorkloadCidrs, *member.WorkloadCIDR)
		}
	}
	if supported, _ := clusternode.Supports(node, protocol.CapabilityFirewallOutbound); supported {
		request.OutboundBlockedIps = p.blocked
	}
	return step{
		command: &controlv1.Command{CommandType: protocol.CapabilityFirewallReconcile, Payload: &controlv1.Command_FirewallReconcile{FirewallReconcile: request}},
		request: request, time: commandTime,
		check: func(r *controlv1.CommandResult) (any, *apiwrite.Map, *apiwrite.Map, error) {
			result := r.GetFirewallReconcile()
			state := result.GetState()
			if !result.GetRollbackCancelled() || !state.GetIngressEnforced() || state.GetDrifted() || state.GetAppliedRevision() != request.GetRevision() ||
				state.GetTable() != firewallTable {
				return nil, nil, nil, errUnsafe
			}
			return result, apiwrite.M("firewall_applied_revision", int64(state.GetAppliedRevision()),
				"firewall_configuration_hash", clusternode.Limit(state.GetConfigurationHash(), 100)), nil, nil
		},
	}
}

func (p *plan) corrosion(node *models.Node) step {
	request := &controlv1.CorrosionReconcileRequest{
		Version: corrosionVersion, ClusterId: p.cluster.UUID, BindAddress: *node.WireGuardIP, NodeDnsName: dnsName(node),
	}
	for _, peer := range p.peers(node) {
		request.Peers = append(request.Peers, *peer.WireGuardIP+":"+gossipPort)
	}
	return step{
		command: &controlv1.Command{CommandType: protocol.CapabilityCorrosionReconcile, Payload: &controlv1.Command_CorrosionReconcile{CorrosionReconcile: request}},
		request: request, time: commandTime,
		check: func(r *controlv1.CommandResult) (any, *apiwrite.Map, *apiwrite.Map, error) {
			result := r.GetCorrosionReconcile()
			state := result.GetState()
			if state.GetVersion() != corrosionVersion || !slices.Contains([]string{"configured", "joining", converged}, state.GetMemberState()) {
				return nil, nil, nil, errUnsafe
			}
			values, columns := corrosionState(state, state.GetMemberState())
			return result, values, columns, nil
		},
	}
}

func corrosionState(state *controlv1.CorrosionInspectResult, status string) (values, columns *apiwrite.Map) {
	values = apiwrite.M("corrosion_endpoint_count", int64(state.GetEndpointCount()), "corrosion_last_convergence_unix_seconds", nil)
	if state.LastConvergenceUnixSeconds != nil {
		values.Set("corrosion_last_convergence_unix_seconds", state.GetLastConvergenceUnixSeconds())
	}
	return values, apiwrite.M("corrosion_status", status, "corrosion_version", state.GetVersion())
}

// joined tells whether Corrosion sees the peers that can answer. An older Sentinel does not count them.
func joined(state *controlv1.CorrosionInspectResult, peers int) bool {
	if state.GetVersion() != corrosionVersion {
		return false
	}
	if state.AliveMemberCount == nil {
		return state.GetMemberState() == converged
	}
	return (state.GetMemberState() == "joining" || state.GetMemberState() == converged) && state.GetAliveMemberCount() >= uint64(peers)
}

// ingress gives every Node the internal names, because Sentinel writes them to Corrosion from any Node. Caddy runs only on an ingress
// Node. There are no routes and no HTTPS yet: plan refuses a cluster with domains, so no certificate is in use.
func (p *plan) ingress(node *models.Node) step {
	request := &controlv1.IngressReconcileRequest{
		Enabled: node.IsIngress, CaddyVersion: caddyVersion, Revision: uint64(p.cluster.DesiredRevision), Names: p.names,
	}
	return step{
		command: &controlv1.Command{CommandType: protocol.CapabilityIngressReconcile, Payload: &controlv1.Command_IngressReconcile{IngressReconcile: request}},
		request: request, time: commandTime,
		check: func(r *controlv1.CommandResult) (any, *apiwrite.Map, *apiwrite.Map, error) {
			result := r.GetIngressReconcile()
			if result == nil || result.GetEnabled() != request.GetEnabled() || result.GetRevision() != request.GetRevision() || result.GetRouteCount() != 0 ||
				result.GetNameCount() != uint64(len(request.GetNames())) || result.GetTlsEnabled() || request.GetEnabled() && !result.GetActive() {
				return nil, nil, nil, errUnsafe
			}
			return result, apiwrite.M("ingress_enabled", result.GetEnabled(), "ingress_active", result.GetActive(),
				"ingress_applied_revision", int64(result.GetRevision()), "ingress_route_count", int64(0), "ingress_name_count", int64(result.GetNameCount()),
				"ingress_caddy_version", clusternode.Limit(result.GetCaddyVersion(), 100), "ingress_tls_enabled", false), nil, nil
		},
	}
}

// peers are the other Nodes that have a key and addresses, also when they are offline.
func (p *plan) peers(node *models.Node) []*models.Node {
	return slices.DeleteFunc(slices.Clone(p.members), func(peer *models.Node) bool {
		return peer.ID == node.ID || !filled(peer.WireGuardPublicKey) || !filled(peer.WireGuardIP) || !filled(peer.WorkloadCIDR)
	})
}

func endpointHost(host string) string {
	if address, err := netip.ParseAddr(host); err == nil && address.Is6() {
		return "[" + host + "]"
	}
	return host
}

var notLabel = regexp.MustCompile(`[^a-z0-9]+`)

// dnsName is the name of the Node in the "nodes" namespace of the internal DNS.
func dnsName(node *models.Node) string {
	name := strings.Trim(notLabel.ReplaceAllString(php.Slug(node.Name), "-"), "-")
	if name == "" {
		name = strings.Trim(notLabel.ReplaceAllString(strings.ToLower(node.UUID), "-"), "-")
	}
	return strings.TrimRight(name[:min(len(name), 63)], "-")
}

// document is a message as the pages and the operations store it, with the field names of the protocol.
func document(message any) any {
	text, err := json.Marshal(message)
	if err != nil {
		return nil
	}
	value, _ := apiwrite.Decode(text)
	return value
}
