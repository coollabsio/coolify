package workload

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodenetwork"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

// PortSpec is a published port in its stored shape.
type PortSpec struct {
	Protocol        string
	Host, Container int64
	Sources         []string
}

// PortLabel is PublishNodeWorkloadPort::label().
func PortLabel(spec PortSpec) string {
	return strings.ToUpper(spec.Protocol) + " " + strconv.FormatInt(spec.Host, 10)
}

var portInteger = regexp.MustCompile(`^[+-]?[0-9]+$`)

func parsePortNumber(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	if !portInteger.MatchString(value) {
		return 0, false
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number < 1 || number > 65535 {
		return 0, false
	}
	return number, true
}

func normalizeCIDR(source string) (string, bool) {
	source = strings.TrimSpace(source)
	if strings.Contains(source, "/") {
		prefix, err := netip.ParsePrefix(source)
		if err != nil || !prefix.Addr().Is4() {
			return "", false
		}
		return prefix.Masked().String(), true
	}
	address, err := netip.ParseAddr(source)
	if err != nil || !address.Is4() || address.Zone() != "" {
		return "", false
	}
	return address.String() + "/32", true
}

var sourceSeparator = regexp.MustCompile(`[\s,]+`)

// ParsePort is PublishNodeWorkloadPort::validated().
func ParsePort(protocol, containerPort, hostPort, sources any) (PortSpec, error) {
	proto := "tcp"
	if protocol != nil {
		proto = strings.ToLower(strings.TrimSpace(apiwrite.String(protocol)))
	}
	containerText := strings.TrimSpace(apiwrite.String(containerPort))
	hostText := strings.TrimSpace(apiwrite.String(hostPort))
	if hostText == "" {
		hostText = containerText
	}
	var sourceList []string
	switch list := sources.(type) {
	case []any:
		for _, item := range list {
			sourceList = append(sourceList, strings.TrimSpace(apiwrite.String(item)))
		}
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			sourceList = append(sourceList, strings.TrimSpace(apiwrite.String(list.Get(key))))
		}
	case string:
		sourceList = sourceSeparator.Split(list, -1)
	default:
		if sources != nil {
			sourceList = sourceSeparator.Split(apiwrite.String(sources), -1)
		}
	}
	filtered := []string{}
	for _, source := range sourceList {
		if source != "" {
			filtered = append(filtered, source)
		}
	}
	errs := apiwrite.NewErrors()
	if proto != "tcp" && proto != "udp" {
		errs.Add("protocol", "Select TCP or UDP.")
	}
	container, containerOK := parsePortNumber(containerText)
	if !containerOK {
		errs.Add("container_port", "Enter a port between 1 and 65535.")
	}
	host, hostOK := parsePortNumber(hostText)
	if !hostOK {
		errs.Add("host_port", "Enter a port between 1 and 65535.")
	}
	if len(filtered) > 64 {
		errs.Add("source_cidrs", "Use at most 64 source addresses.")
	}
	normalized := []string{}
	var invalid []string
	for _, source := range filtered {
		value, ok := normalizeCIDR(source)
		if !ok {
			invalid = append(invalid, source)
			continue
		}
		if !slices.Contains(normalized, value) {
			normalized = append(normalized, value)
		}
	}
	if len(invalid) > 0 {
		shown := invalid
		if len(shown) > 5 {
			shown = shown[:5]
		}
		errs.Add("source_cidrs", "Not an IPv4 address or CIDR: "+strings.Join(shown, ", ")+".")
	}
	if errs.Any() {
		return PortSpec{}, &Invalid{errs}
	}
	return PortSpec{Protocol: proto, Host: host, Container: container, Sources: normalized}, nil
}

// clusterOf returns the cluster of the first placement of a workload.
func clusterOf(u *apiwrite.Unit, workload int64) (*models.NodeCluster, error) {
	ids, err := models.Select[int64](u.Ctx, `SELECT n.node_cluster_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id
 WHERE p.node_workload_id=$1 AND n.node_cluster_id IS NOT NULL ORDER BY n.id LIMIT 1`, workload)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return models.First[models.NodeCluster](u.Ctx, "", "id=$1", *ids[0])
}

func clusterNodes(u *apiwrite.Unit, cluster int64) ([]*models.Node, error) {
	return models.List[models.Node](u.Ctx, "name", "node_cluster_id=$1", cluster)
}

// supportsCapability tells whether every usable Node of the cluster reports a capability.
func clusterSupports(u *apiwrite.Unit, cluster int64, capability string) (bool, error) {
	nodes, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1 AND is_usable", cluster)
	if err != nil || len(nodes) == 0 {
		return false, err
	}
	for _, node := range nodes {
		if supported, _ := clusternode.Supports(node, capability); !supported {
			return false, nil
		}
	}
	return true, nil
}

// PublishedPortsSupported is NodeCluster::supportsPublishedPorts().
func PublishedPortsSupported(u *apiwrite.Unit, cluster *models.NodeCluster) (bool, error) {
	if cluster == nil {
		return false, nil
	}
	return clusterSupports(u, cluster.ID, protocol.CapabilityFirewallPublishedPorts)
}

// OutboundBlockingSupported is NodeCluster::supportsOutboundBlocking().
func OutboundBlockingSupported(u *apiwrite.Unit, cluster *models.NodeCluster) (bool, error) {
	if cluster == nil {
		return false, nil
	}
	return clusterSupports(u, cluster.ID, protocol.CapabilityFirewallOutbound)
}

func reservedHostPorts(u *apiwrite.Unit, cluster *models.NodeCluster) (map[int64]string, error) {
	reserved := map[int64]string{
		53: "the internal DNS of the cluster", 80: "HTTP ingress", 443: "HTTPS ingress", cluster.WireGuardPort: "the WireGuard network of the cluster",
		8787: "Corrosion service discovery", 8080: "the Corrosion API", 8888: "the Sentinel API",
	}
	for port := int64(7800); port <= 7899; port++ {
		reserved[port] = "volume moves and image copies between servers"
	}
	nodes, err := models.List[models.Node](u.Ctx, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		if _, exists := reserved[node.Port]; !exists {
			reserved[node.Port] = "SSH on server " + node.Name
		}
	}
	return reserved, nil
}

func unavailableReason(u *apiwrite.Unit, cluster *models.NodeCluster, spec PortSpec) (string, error) {
	reserved, err := reservedHostPorts(u, cluster)
	if err != nil {
		return "", err
	}
	if reason, ok := reserved[spec.Host]; ok {
		return PortLabel(spec) + " is reserved for " + reason + ".", nil
	}
	taken, err := models.First[models.NodePublishedPort](u.Ctx, "id",
		"node_cluster_id=$1 AND protocol=$2 AND host_port=$3", cluster.ID, spec.Protocol, spec.Host)
	if err != nil {
		return "", err
	}
	if taken == nil {
		return "", nil
	}
	name := "another application"
	if owner, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", taken.NodeWorkloadID); err != nil {
		return "", err
	} else if owner != nil && owner.Name != "" {
		name = owner.Name
	}
	return PortLabel(spec) + " is already published by " + name + ".", nil
}

// queueCluster queues a network revision and a workload set for each Node of the cluster in the same transaction.
func queueCluster(u *apiwrite.Unit, cluster int64) error {
	if _, err := nodenetwork.Queue(u, cluster); err != nil {
		return err
	}
	nodes, err := models.Pluck[models.Node, int64](u.Ctx, "id", "id", "node_cluster_id=$1", cluster)
	if err != nil {
		return err
	}
	for _, id := range nodes {
		u.Dispatch(clusternode.SetJob(id, false, 0))
	}
	return nil
}

func ensureMayOpenOnCluster(u *apiwrite.Unit, cluster *models.NodeCluster, actor clusternode.Actor) error {
	nodes, err := models.List[models.Node](u.Ctx, "name", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return err
	}
	var denied []string
	for _, node := range nodes {
		allowed, err := clusternode.PlaceResource(u.Ctx, actor, node.ID)
		if err != nil {
			return err
		}
		if !allowed {
			denied = append(denied, node.Name)
		}
	}
	if len(denied) > 0 {
		return invalid("host_port", "A published port opens on every server of the cluster, so it needs write access on the whole team or on a resource on each server. You have none on: "+strings.Join(denied, ", ")+".")
	}
	return nil
}

// PublishPort is PublishNodeWorkloadPort::handle(). The caller checks update on the workload. actor is for placeResource.
func PublishPort(u *apiwrite.Unit, workloadID int64, protocol, containerPort, hostPort, sources any, actor clusternode.Actor) (*models.NodePublishedPort, error) {
	cluster, err := clusterOf(u, workloadID)
	if err != nil {
		return nil, err
	}
	if cluster == nil {
		return nil, invalid("container_port", "Place the application on a server of a cluster first.")
	}
	replicas, err := Replicas(u.Ctx, workloadID)
	if err != nil {
		return nil, err
	}
	workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
	if err != nil || workload == nil {
		return nil, err
	}
	if replicas > 1 || workload.Replicas > 1 {
		return nil, invalid("container_port", "An application with more than 1 replica cannot publish a port. Set the replicas to 1 first.")
	}
	spec, err := ParsePort(protocol, containerPort, hostPort, sources)
	if err != nil {
		return nil, err
	}
	if err := ensureMayOpenOnCluster(u, cluster, actor); err != nil {
		return nil, err
	}
	// Lock the cluster in the transaction, then check the port again.
	locked, err := models.Lock[models.NodeCluster](u.Ctx, cluster.ID)
	if err != nil || locked == nil {
		return nil, err
	}
	if workload, err = models.Lock[models.NodeWorkload](u.Ctx, workloadID); err != nil || workload == nil {
		return nil, err
	}
	reason, err := unavailableReason(u, locked, spec)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, invalid("host_port", reason)
	}
	var sourceValue any
	if len(spec.Sources) > 0 {
		sourceValue = listOrNil(spec.Sources)
	}
	port, err := models.Create[models.NodePublishedPort](u.Ctx, apiwrite.M(
		"node_cluster_id", locked.ID, "node_workload_id", workload.ID, "protocol", spec.Protocol,
		"host_port", spec.Host, "container_port", spec.Container, "source_cidrs", sourceValue,
	))
	if err != nil {
		if apiwrite.IsUniqueViolation(err) {
			return nil, invalid("host_port", PortLabel(spec)+" is already published in this cluster.")
		}
		return nil, err
	}
	if err := queueCluster(u, locked.ID); err != nil {
		return nil, err
	}
	return port, nil
}

// RemovePort is RemoveNodePublishedPort::handle(). The caller checks update on the workload.
func RemovePort(u *apiwrite.Unit, port *models.NodePublishedPort) error {
	if _, err := models.Lock[models.NodeCluster](u.Ctx, port.NodeClusterID); err != nil {
		return err
	}
	if err := models.Delete(u.Ctx, port); err != nil {
		return err
	}
	return queueCluster(u, port.NodeClusterID)
}

// SaveOutbound is UpdateNodeWorkloadSettings::outbound() without previews.
func SaveOutbound(u *apiwrite.Unit, workloadID int64, enabled bool) error {
	found, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
	if err != nil || found == nil {
		return err
	}
	if found.PreviewOfID != nil {
		return invalid("is_outbound_enabled", "A preview uses the outbound setting of its application.")
	}
	cluster, err := clusterOf(u, found.ID)
	if err != nil {
		return err
	}
	var lockedCluster *models.NodeCluster
	if cluster != nil {
		if lockedCluster, err = models.Lock[models.NodeCluster](u.Ctx, cluster.ID); err != nil || lockedCluster == nil {
			return err
		}
	}
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, workloadID)
	if err != nil || workload == nil {
		return err
	}
	if !enabled && lockedCluster != nil {
		supported, err := OutboundBlockingSupported(u, lockedCluster)
		if err != nil {
			return err
		}
		if !supported {
			return invalid("is_outbound_enabled", "Blocking outbound traffic needs the latest Sentinel on every server of the cluster.")
		}
	}
	if err := models.Update(u.Ctx, workload, apiwrite.M("is_outbound_enabled", enabled)); err != nil {
		return err
	}
	if lockedCluster != nil {
		if err := queueCluster(u, lockedCluster.ID); err != nil {
			return err
		}
	}
	return nil
}

// PortsData is what ClusterPublishedPorts::for() gives the Published Ports page.
type PortRow struct {
	UUID            string
	Label           string
	Protocol        string
	Host, Container int64
	Sources         []string
}

type PortServer struct {
	Name, IP        string
	RunsApplication bool
}

type PortsView struct {
	Cluster   *models.NodeCluster
	Ports     []PortRow
	Servers   []PortServer
	Supported bool
	Outbound  bool
}

// PublishedPortsView reads the data of the Published Ports page.
func PublishedPortsView(u *apiwrite.Unit, workload *models.NodeWorkload) (*PortsView, error) {
	cluster, err := clusterOf(u, workload.ID)
	if err != nil {
		return nil, err
	}
	ports, err := models.List[models.NodePublishedPort](u.Ctx, "protocol, host_port", "node_workload_id=$1", workload.ID)
	if err != nil {
		return nil, err
	}
	view := &PortsView{Cluster: cluster, Ports: []PortRow{}, Servers: []PortServer{}}
	workloadsByKey := map[int64]bool{}
	if cluster != nil {
		members, err := clusterNodes(u, cluster.ID)
		if err != nil {
			return nil, err
		}
		placements, err := models.Select[int64](u.Ctx, "SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1", workload.ID)
		if err != nil {
			return nil, err
		}
		for _, id := range placements {
			workloadsByKey[*id] = true
		}
		for _, node := range members {
			if node.TeamID != workload.TeamID || node.IP == "" || !isIPv4(node.IP) {
				continue
			}
			view.Servers = append(view.Servers, PortServer{Name: node.Name, IP: node.IP, RunsApplication: workloadsByKey[node.ID]})
		}
		if view.Supported, err = PublishedPortsSupported(u, cluster); err != nil {
			return nil, err
		}
		if view.Outbound, err = OutboundBlockingSupported(u, cluster); err != nil {
			return nil, err
		}
	}
	for _, port := range ports {
		spec := PortSpec{Protocol: port.Protocol, Host: port.HostPort, Container: port.ContainerPort, Sources: []string{}}
		if port.SourceCidrs != nil {
			list, _ := port.SourceCidrs.Decode().([]any)
			for _, item := range list {
				spec.Sources = append(spec.Sources, apiwrite.String(item))
			}
		}
		view.Ports = append(view.Ports, PortRow{UUID: port.UUID, Label: PortLabel(spec), Protocol: strings.ToUpper(port.Protocol),
			Host: port.HostPort, Container: port.ContainerPort, Sources: spec.Sources})
	}
	return view, nil
}

func isIPv4(value string) bool {
	address, err := netip.ParseAddr(value)
	return err == nil && address.Is4() && address.Zone() == ""
}
