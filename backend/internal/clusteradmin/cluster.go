package clusteradmin

import (
	"context"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
)

const (
	imageLoadCapability  = "image.load.v1"
	imageServeCapability = "image.serve.v1"
	imageFetchCapability = "image.fetch.v1"
)

// Activated tells whether the network of the cluster ran, or waits for a newer revision. NodeCluster::hasActivatedNetwork().
func Activated(cluster *models.NodeCluster) bool {
	return cluster.NetworkStatus == nodenetwork.Active || cluster.NetworkStatus == nodenetwork.Degraded || cluster.LastReconciledAt != nil
}

// Nodes are the member Nodes of the cluster in name order.
func Nodes(ctx context.Context, cluster *models.NodeCluster) ([]*models.Node, error) {
	return models.ListOwned[models.Node](ctx, cluster.TeamID, "name", "node_cluster_id=$2", cluster.ID)
}

// MeshWorkloads are the workloads that run on a Node of the cluster. A preview is not a mesh workload.
func MeshWorkloads(ctx context.Context, cluster *models.NodeCluster) ([]*models.NodeWorkload, error) {
	return models.ListOwned[models.NodeWorkload](ctx, cluster.TeamID, "name", `preview_of_id IS NULL
 AND EXISTS (SELECT 1 FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE p.node_workload_id=node_workloads.id AND n.node_cluster_id=$2)`, cluster.ID)
}

// NeedsNetworkRepair tells whether the SSH repair can help the cluster.
func NeedsNetworkRepair(ctx context.Context, cluster *models.NodeCluster) (bool, error) {
	if cluster.NetworkStatus == nodenetwork.Degraded || cluster.NetworkStatus == nodenetwork.Error || cluster.NetworkStatus == "failed" {
		return true, nil
	}
	return models.Exists[models.Node](ctx, "node_cluster_id=$1 AND network_applied_revision IS NOT NULL AND NOT is_reachable", cluster.ID)
}

// HasNodesNeedingAttention tells whether a server row shows a warning in the menu.
func HasNodesNeedingAttention(ctx context.Context, cluster *models.NodeCluster) (bool, error) {
	return models.Exists[models.Node](ctx, `node_cluster_id=$1 AND (NOT is_usable OR network_status IN ('pending','error')
 OR network_applied_revision IS NULL OR network_applied_revision<>$2 OR corrosion_status IS NULL OR corrosion_status<>'converged')`, cluster.ID, cluster.DesiredRevision)
}

// SupportsIngressTLS tells whether the cluster can order certificates. NodeCluster::supportsIngressTls().
func SupportsIngressTLS(ctx context.Context, cluster *models.NodeCluster) (bool, error) {
	if config.Get().Nodes.ACMEDirectory == "" {
		return false, nil
	}
	members, err := Nodes(ctx, cluster)
	if err != nil {
		return false, err
	}
	ingress := false
	for _, node := range members {
		if node.IsIngress {
			ingress = true
		}
		if supported, known := clusternode.Supports(node, protocol.CapabilityIngressTLS); !(supported && known) {
			return false, nil
		}
	}
	return ingress, nil
}

// CanIssueTLS tells whether the Node can order certificates now. NodeCluster::canIssueTls().
func CanIssueTLS(cluster *models.NodeCluster, node *models.Node) bool {
	supported, known := clusternode.Supports(node, protocol.CapabilityIngressTLS)
	return node.NodeClusterID != nil && *node.NodeClusterID == cluster.ID && node.IsIngress &&
		nodenetwork.Connected(node) && supported && known
}

// IsRotating tells whether an HTTPS key rotation is in progress.
func IsRotating(cluster *models.NodeCluster) bool {
	return cluster.IngressTLSPreviousKey != nil && *cluster.IngressTLSPreviousKey != ""
}

func hasKey(secret *models.Secret) bool {
	return secret != nil && *secret != ""
}

// SupportsIngressTLSRotation tells whether each ingress Node can open the old and the new key.
func SupportsIngressTLSRotation(ctx context.Context, cluster *models.NodeCluster) (bool, error) {
	members, err := Nodes(ctx, cluster)
	if err != nil {
		return false, err
	}
	for _, node := range members {
		if !node.IsIngress {
			continue
		}
		if supported, known := clusternode.Supports(node, protocol.CapabilityIngressTLSRotation); !(supported && known) {
			return false, nil
		}
	}
	return true, nil
}

// CanRotateTLSKey tells whether the HTTPS key can be replaced now. NodeCluster::canRotateIngressTlsKey().
func CanRotateTLSKey(ctx context.Context, cluster *models.NodeCluster) (bool, error) {
	if !hasKey(cluster.IngressTLSKey) || IsRotating(cluster) {
		return false, nil
	}
	if supported, err := SupportsIngressTLS(ctx, cluster); err != nil || !supported {
		return false, err
	}
	return SupportsIngressTLSRotation(ctx, cluster)
}

// LocalImageStorageError is NodeCluster::localImageStorageError().
func LocalImageStorageError(ctx context.Context, cluster *models.NodeCluster) (string, error) {
	members, err := models.ListOwned[models.Node](ctx, cluster.TeamID, "name", "node_cluster_id=$2", cluster.ID)
	if err != nil {
		return "", err
	}
	required := []string{imageLoadCapability}
	if len(members) > 1 {
		required = []string{imageLoadCapability, imageServeCapability, imageFetchCapability}
	}
	var old []string
	for _, node := range members {
		for _, capability := range required {
			if supported, known := clusternode.Supports(node, capability); !(supported && known) {
				old = append(old, node.Name)
				break
			}
		}
	}
	if len(old) == 0 {
		return "", nil
	}
	return "Sentinel on " + strings.Join(old, ", ") + " cannot keep builds on the servers of the cluster. Upgrade Sentinel there, or select an external registry in the Advanced settings of the cluster (Image storage).", nil
}

// ImageStorageLabel is ClusterPageData::imageStorageLabel().
func ImageStorageLabel(ctx context.Context, cluster *models.NodeCluster) (string, error) {
	if cluster.ImageStorage != nil && *cluster.ImageStorage == "external" {
		return "External registry (" + phpvalue.OrEmpty(cluster.ImageRepository) + ")", nil
	}
	problem, err := LocalImageStorageError(ctx, cluster)
	if err != nil {
		return "", err
	}
	if problem != "" {
		return problem, nil
	}
	return "On the servers", nil
}

// HTTPSKeySummary is ClusterPageData::httpsKeySummary().
func HTTPSKeySummary(ctx context.Context, cluster *models.NodeCluster) (string, error) {
	if IsRotating(cluster) {
		return "A rotation is in progress. The certificate issuer is encrypting the certificate keys again with the new key.", nil
	}
	if !hasKey(cluster.IngressTLSKey) {
		return "Coolify creates the key at the next network sync.", nil
	}
	canRotate, err := CanRotateTLSKey(ctx, cluster)
	if err != nil {
		return "", err
	}
	if !canRotate {
		return "Rotation needs a Sentinel version with key rotation on every ingress server. Upgrade Sentinel on the cluster first.", nil
	}
	return "The key is in use. Rotation takes effect without downtime.", nil
}

// RunsBuilds tells whether the cluster builds images. NodeCluster::runsBuilds().
func RunsBuilds(ctx context.Context, cluster *models.NodeCluster) (bool, error) {
	ids, err := models.Pluck[models.Node, int64](ctx, "id", "", "node_cluster_id=$1", cluster.ID)
	if err != nil || len(ids) == 0 {
		return false, err
	}
	build := false
	if build, err = models.Exists[models.NodeBuild](ctx, "node_id=ANY($1)", ids); err != nil || build {
		return build, err
	}
	return models.Exists[models.NodeWorkload](ctx, `source_type IN ('dockerfile','railpack','static','dockerfile_inline')
 AND id IN (SELECT node_workload_id FROM node_workload_nodes WHERE node_id=ANY($1))`, ids)
}

// NodeNetworkState is NodeCluster::nodeNetworkState().
func NodeNetworkState(cluster *models.NodeCluster, node *models.Node) string {
	if node.NetworkStatus != nil && *node.NetworkStatus == nodenetwork.Error {
		return nodenetwork.Error
	}
	if node.NetworkStatus != nil && *node.NetworkStatus == nodenetwork.Pending {
		return nodenetwork.Pending
	}
	if node.NetworkAppliedRevision != nil && *node.NetworkAppliedRevision == cluster.DesiredRevision &&
		node.CorrosionStatus != nil && *node.CorrosionStatus == "converged" {
		return "converged"
	}
	return nodenetwork.Pending
}

// NodeIngressState is NodeCluster::nodeIngressState().
func NodeIngressState(cluster *models.NodeCluster, node *models.Node) string {
	if !node.IsIngress {
		return "off"
	}
	metadata := clusternode.Metadata(node)
	if metadata.Get("ingress_active") == true && apiwrite.Int(metadata.Get("ingress_applied_revision")) == cluster.DesiredRevision {
		return "active"
	}
	return "pending"
}

// IsOffline is NotifyNodeReachability::isOffline(). Go has no recent-heartbeat record, so an unreachable Node without a connection counts.
func IsOffline(node *models.Node) bool {
	return node.UnreachableNotifiedAt != nil && !nodenetwork.Connected(node)
}

// HasNoOnlineIngressNode is NodeCluster::hasNoOnlineIngressNode().
func HasNoOnlineIngressNode(members []*models.Node) bool {
	ingress := false
	for _, node := range members {
		if node.IsIngress {
			ingress = true
			if node.IsUsable && !IsOffline(node) {
				return false
			}
		}
	}
	return ingress
}

// NodeBuildState is ClusterPageData::nodeBuildState().
func NodeBuildState(node *models.Node, clusterRunsBuilds bool) string {
	metadata := clusternode.Metadata(node)
	if node.Role == "controller" || !node.IsBuilder {
		return "off"
	}
	if apiwrite.Filled(metadata.Get("build_error")) {
		return "error"
	}
	if metadata.Get("builder_running") == true {
		return "active"
	}
	if clusterRunsBuilds {
		return "pending"
	}
	return "ready"
}

// HasPendingNodes is ClusterPageData::hasPendingNodes().
func HasPendingNodes(cluster *models.NodeCluster, members []*models.Node, clusterRunsBuilds bool) bool {
	for _, node := range members {
		if NodeNetworkState(cluster, node) == nodenetwork.Pending || NodeIngressState(cluster, node) == "pending" ||
			NodeBuildState(node, clusterRunsBuilds) == "pending" {
			return true
		}
	}
	return false
}

// Architecture is the CPU architecture of the Node, or nil when it is not known.
func Architecture(node *models.Node) any {
	if name := workload.Architecture(node); name != "" {
		return name
	}
	return nil
}

// OperationSummary is ClusterPageData::operationSummary().
func OperationSummary(operation *models.NodeOperation) (title, status, statusType string) {
	title = apiwrite.Title(strings.ReplaceAll(strings.ReplaceAll(operation.CommandType, ".v1", ""), ".", " "))
	status = apiwrite.Title(strings.ReplaceAll(operation.Status, "_", " "))
	switch operation.Status {
	case clusternode.Succeeded:
		statusType = "success"
	case clusternode.Failed, clusternode.TimedOut:
		statusType = "error"
	case clusternode.Cancelled:
		statusType = "neutral"
	default:
		statusType = "warning"
	}
	return
}

// DomainPorts are the container ports that the domains of the application use.
func DomainPorts(item *models.NodeWorkload) []int64 {
	seen := map[int64]bool{}
	ports := []int64{}
	list, _ := item.DomainRoutes.Decode().([]any)
	for _, item := range list {
		route, ok := item.(*apiwrite.Map)
		if !ok || route == nil {
			continue
		}
		port := apiwrite.Int(route.Get("port"))
		if !seen[port] {
			seen[port] = true
			ports = append(ports, port)
		}
	}
	return ports
}

// NodeStatus is the status of a server as the pages show it, with the type of the badge.
func NodeStatus(node *models.Node) (label, kind string) {
	switch {
	case !node.IsReachable:
		return "Unreachable", "error"
	case !node.IsUsable:
		return "Not ready", "warning"
	}
	return "Ready", "success"
}
